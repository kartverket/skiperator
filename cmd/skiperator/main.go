package main

import (
	"context"
	"crypto/tls"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kartverket/skiperator/v2/internal/config"
	"github.com/kartverket/skiperator/v2/pkg/resourcegenerator/imagepullsecret"
	"github.com/kartverket/skiperator/v2/pkg/resourcegenerator/networkpolicy/defaultdeny"
	"github.com/kartverket/skiperator/v2/pkg/util"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/kartverket/skiperator/v2/internal/controllers"
	"github.com/kartverket/skiperator/v2/internal/controllers/common"
	webhookv1beta1 "github.com/kartverket/skiperator/v2/internal/webhook"
	"github.com/kartverket/skiperator/v2/pkg/k8sfeatures"
	"github.com/kartverket/skiperator/v2/pkg/log"
	"github.com/kartverket/skiperator/v2/pkg/metrics/usage"
	"github.com/kartverket/skiperator/v2/pkg/resourceschemas"
	"go.uber.org/zap/zapcore"
	apiextensionsclient "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/certwatcher"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	// Import all Kubernetes client auth plugins (e.g. Azure, GCP, OIDC, etc.)
	// to ensure that exec-entrypoint and run can make use of them.
	_ "k8s.io/client-go/plugin/pkg/client/auth"

	realzap "go.uber.org/zap"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
)

//+kubebuilder:rbac:groups=coordination.k8s.io,resources=leases,verbs=get;create;update
//+kubebuilder:rbac:groups=core,resources=events,verbs=create

var (
	scheme   = runtime.NewScheme()
	setupLog = ctrl.Log.WithName("setup")

	Version = "dev"
	Commit  = "N/A"
)

func init() {
	resourceschemas.AddSchemas(scheme)
}

func main() {
	encCfg := realzap.NewProductionEncoderConfig()
	encCfg.EncodeTime = zapcore.ISO8601TimeEncoder

	webhookCertDir := flag.String("webhook-cert-dir", "", "Directory containing webhook TLS certificate and key. Must be set if enabled in global config.")
	webhookCertName := flag.String("webhook-cert-name", "tls.crt", "Name of the webhook TLS certificate file")
	webhookKeyName := flag.String("webhook-key-name", "tls.key", "Name of the webhook TLS key file")
	webhookHost := flag.String("webhook-host", "", "Host to bind webhook server to. Use 0.0.0.0 to bind to all interfaces for local kind development.")
	webhookPort := flag.Int("webhook-port", 9443, "Port for webhook server to listen on")
	flag.Parse()

	// Set a temporary logger for the config loading, the real logger is initialized later with values from config
	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&zap.Options{
		Encoder:     zapcore.NewJSONEncoder(encCfg),
		Development: true,
		Level:       zapcore.InfoLevel,
		DestWriter:  os.Stdout,
	})))

	kubeconfig := ctrl.GetConfigOrDie()

	configClient, err := client.New(kubeconfig, client.Options{Scheme: scheme})
	if err != nil {
		setupLog.Error(err, "could not create config check client")
		os.Exit(1)
	}

	// If loading configuration takes over 15 seconds, something is seriously wrong.
	// We should let skiperator crash and let a new process attempt to load the configuration again.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// load global config. exit on error
	err = config.LoadConfig(ctx, configClient)
	if err != nil {
		setupLog.Error(err, "could not load global config")
		os.Exit(1)
	}
	setupLog.Info("Successfully loaded global config")
	activeConfig := config.GetActiveConfig()

	setupLog.Info(fmt.Sprintf("Running skiperator %s (commit %s), with %d concurrent reconciles", Version, Commit, activeConfig.ConcurrentReconciles))

	parsedLogLevel, _ := zapcore.ParseLevel(activeConfig.LogLevel)
	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&zap.Options{
		Encoder:     zapcore.NewJSONEncoder(encCfg),
		Development: !activeConfig.IsDeployment,
		Level:       parsedLogLevel,
		DestWriter:  os.Stdout,
	})))

	if !activeConfig.IsDeployment && !strings.Contains(kubeconfig.Host, "https://127.0.0.1") {
		setupLog.Info("Tried to start skiperator with non-local kubecontext. Exiting to prevent havoc.")
		os.Exit(1)
	}
	setupLog.Info(fmt.Sprintf("Starting skiperator using kube-apiserver at %s", kubeconfig.Host))

	detectK8sVersion(kubeconfig)
	requireGatewayAPI(ctx, kubeconfig)

	pprofBindAddr := ""
	if activeConfig.EnableProfiling {
		pprofBindAddr = ":8281"
	}

	var webhookCertWatcher *certwatcher.CertWatcher
	var webhookServer webhook.Server
	if activeConfig.EnableWebhooks {
		var webhookTLSOpts = []func(*tls.Config){}

		// Initialize webhook certificate watcher if webhook cert directory is provided
		if len(*webhookCertDir) > 0 {
			if !fs.ValidPath(*webhookCertName) {
				setupLog.Error(fmt.Errorf("webhook cert directory '%s' is invalid", *webhookCertDir), "invalid path")
				os.Exit(1)
			}

			certPath := filepath.Join(*webhookCertDir, *webhookCertName)
			keyPath := filepath.Join(*webhookCertDir, *webhookKeyName)

			setupLog.Info("Initializing webhook certificate watcher using provided certificates",
				"webhook-cert-dir", *webhookCertDir, "webhook-cert-name", *webhookCertName, "webhook-key-name", *webhookKeyName)

			webhookCertWatcher, err = certwatcher.New(certPath, keyPath)
			if err != nil {
				setupLog.Error(err, "Failed to initialize webhook certificate watcher")
				os.Exit(1)
			}

			webhookTLSOpts = append(webhookTLSOpts, func(config *tls.Config) {
				config.GetCertificate = webhookCertWatcher.GetCertificate
			})
		} else {
			setupLog.Info("No webhook certificate directory provided - exiting")
			os.Exit(1)
		}

		webhookServer = webhook.NewServer(webhook.Options{
			TLSOpts: webhookTLSOpts,
			Host:    *webhookHost,
			Port:    *webhookPort,
		})
	} else {
		setupLog.Info("Webhooks are disabled. Skipping webhook certificate watcher initialization.")
	}

	// Create a new manager
	opts := ctrl.Options{
		Scheme:                  scheme,
		HealthProbeBindAddress:  ":8081",
		LeaderElection:          activeConfig.LeaderElection,
		LeaderElectionNamespace: activeConfig.LeaderElectionNamespace,
		Metrics:                 metricsserver.Options{BindAddress: ":8181"},
		LeaderElectionID:        "skiperator",
		PprofBindAddress:        pprofBindAddr,
	}
	if activeConfig.EnableWebhooks {
		opts.WebhookServer = webhookServer
	}

	mgr, err := ctrl.NewManager(kubeconfig, opts)
	if err != nil {
		setupLog.Error(err, "unable to start manager")
		os.Exit(1)
	}

	// Signal-driven context shared by the usage-metrics goroutine and the
	// manager, so background work stops cleanly on shutdown.
	signalCtx := ctrl.SetupSignalHandler()

	// Run leader-specific tasks when elected
	go func() {
		select {
		case <-mgr.Elected(): // Wait until this instance is elected as leader
		case <-signalCtx.Done():
			return
		}
		setupLog.Info("I am the captain now – configuring usage metrics")
		if err := usage.NewUsageMetrics(signalCtx, kubeconfig, log.NewLogger().WithName("usage-metrics")); err != nil {
			setupLog.Error(err, "unable to configure usage metrics")
		}
	}()

	// Setup all controllers
	err = (&controllers.ApplicationReconciler{
		ReconcilerBase:   common.NewFromManager(mgr, mgr.GetEventRecorderFor("application-controller")),
		SkiperatorConfig: activeConfig,
	}).SetupWithManager(mgr, activeConfig.ConcurrentReconciles)
	if err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "Application")
		os.Exit(1)
	}

	// Setup webhooks first
	if activeConfig.EnableWebhooks {
		if err := webhookv1beta1.SetupSkipJobWebhookWithManager(mgr); err != nil {
			setupLog.Error(err, "unable to create webhook", "webhook", "SKIPJob")
			os.Exit(1)
		}

		// Add certificate watcher
		if webhookCertWatcher != nil {
			setupLog.Info("Adding webhook certificate watcher to manager")
			if err := mgr.Add(webhookCertWatcher); err != nil {
				setupLog.Error(err, "unable to add webhook certificate watcher to manager")
				os.Exit(1)
			}
		}
	}

	var skipClusterList *config.SKIPClusterList
	if activeConfig.ClusterCIDRExclusionEnabled {
		err = config.ValidateSKIPClusterList(&activeConfig.ClusterCIDRMap)
		if err != nil {
			setupLog.Error(err, "could not load SKIP cluster config")
			os.Exit(1)
		} else {
			skipClusterList = &activeConfig.ClusterCIDRMap
		}
	}

	err = (&controllers.SKIPJobReconciler{
		ReconcilerBase:   common.NewFromManager(mgr, mgr.GetEventRecorderFor("skipjob-controller")),
		SkiperatorConfig: activeConfig,
	}).SetupWithManager(mgr)
	if err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "SKIPJob")
		os.Exit(1)
	}

	err = (&controllers.RoutingReconciler{
		ReconcilerBase: common.NewFromManager(mgr, mgr.GetEventRecorderFor("routing-controller")),
	}).SetupWithManager(mgr)
	if err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "Routing")
		os.Exit(1)
	}
	var regSecrets []imagepullsecret.RegistryCredentialSecret
	for _, registry := range activeConfig.RegistrySecretRefs {
		secret, regErr := util.GetSecret(configClient, ctx, types.NamespacedName{
			Namespace: "skiperator-system",
			Name:      registry.SecretName,
		})
		if regErr != nil {
			setupLog.Error(regErr, "unable to fetch registry credential secret configuration", "controller", "Namespace")
			os.Exit(1)
		} else {
			regcredSecret := imagepullsecret.RegistryCredentialSecret{
				Registry:  registry.Registry,
				Secret:    secret,
				SecretKey: registry.SecretKey,
			}
			regSecrets = append(regSecrets, regcredSecret)
		}
	}
	ps, err := imagepullsecret.NewImagePullSecret(regSecrets...)
	if err != nil {
		setupLog.Error(err, "unable to create image pull secret configuration", "controller", "Namespace")
		os.Exit(1)
	}
	setupLog.Info("initialized image pull secret", "controller", "Namespace", "registry-count", len(activeConfig.RegistrySecretRefs))

	dd, err := defaultdeny.NewDefaultDenyNetworkPolicy(skipClusterList, activeConfig.ClusterCIDRExclusionEnabled)
	if err != nil {
		setupLog.Error(err, "unable to create default deny network policy configuration", "controller", "Namespace")
		os.Exit(1)
	}

	err = (&controllers.NamespaceReconciler{
		ReconcilerBase: common.NewFromManager(mgr, mgr.GetEventRecorderFor("namespace-controller")),
		PullSecret:     ps,
		DefaultDeny:    dd,
	}).SetupWithManager(mgr)
	if err != nil {
		setupLog.Error(err, "unable to create controller", "controller", "Namespace")
		os.Exit(1)
	}

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		setupLog.Error(err, "unable to set up health check")
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		setupLog.Error(err, "unable to set up ready check")
		os.Exit(1)
	}
	setupLog.Info("starting manager")
	if err := mgr.Start(signalCtx); err != nil {
		setupLog.Error(err, "problem running manager")
		os.Exit(1)
	}
}

func detectK8sVersion(kubeconfig *rest.Config) {
	disco, err := discovery.NewDiscoveryClientForConfig(kubeconfig)
	if err != nil {
		setupLog.Error(err, "could not get discovery client")
		os.Exit(1)
	}
	ver, err := disco.ServerVersion()
	if err != nil {
		setupLog.Error(err, "could not get server version")
		os.Exit(1)
	}
	k8sfeatures.NewVersionInfo(ver)
	setupLog.Info("detected server version", "version", ver)
}

func requireGatewayAPI(ctx context.Context, kubeconfig *rest.Config) {
	xc, err := apiextensionsclient.NewForConfig(kubeconfig)
	if err != nil {
		setupLog.Error(err, "could not create API extensions client")
		os.Exit(1)
	}

	err = k8sfeatures.CheckCRDsPresent(
		ctx,
		xc,
		k8sfeatures.CRDRequirement{Name: "gateways.gateway.networking.k8s.io", Versions: []string{"v1"}},
		k8sfeatures.CRDRequirement{Name: "httproutes.gateway.networking.k8s.io", Versions: []string{"v1"}},
		k8sfeatures.CRDRequirement{Name: "listenersets.gateway.networking.k8s.io", Versions: []string{"v1"}},
	)
	if err != nil {
		setupLog.Error(err, "Gateway API >= 1.5.0 is required")
		os.Exit(1)
	}
	setupLog.Info("detected Gateway API v1 with ListenerSet support")
}
