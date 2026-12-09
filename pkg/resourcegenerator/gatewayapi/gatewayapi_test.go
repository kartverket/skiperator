package gatewayapi

import (
	"context"
	"testing"
	"time"

	commontypes "github.com/kartverket/skiperator/v2/api/common"
	"github.com/kartverket/skiperator/v2/api/common/istiotypes"
	skiperatorv1alpha1 "github.com/kartverket/skiperator/v2/api/v1alpha1"
	"github.com/kartverket/skiperator/v2/internal/config"
	"github.com/kartverket/skiperator/v2/pkg/gwapi"
	"github.com/kartverket/skiperator/v2/pkg/log"
	"github.com/kartverket/skiperator/v2/pkg/mesh"
	"github.com/kartverket/skiperator/v2/pkg/reconciliation"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	gatewayapiv1 "sigs.k8s.io/gateway-api/apis/v1"
)

func TestApplicationStandardRoutingWithoutIngresses(t *testing.T) {
	app := &skiperatorv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "app", Namespace: "team-a"},
		Spec: skiperatorv1alpha1.ApplicationSpec{
			Image:           "image",
			Port:            8080,
			RoutingProvider: skiperatorv1alpha1.RoutingProviderStandard,
			RedirectToHTTPS: skiperatorv1alpha1Bool(true),
		},
	}
	r := reconciliation.NewApplicationReconciliation(context.Background(), app, log.NewLogger(), mesh.ModeNone, nil, nil, config.SkiperatorConfig{})

	require.NoError(t, Generate(r))

	// Routes without parentRefs would never be programmed, so none are created.
	assert.Empty(t, r.GetResources())
}

func TestApplicationStandardRouting(t *testing.T) {
	app := &skiperatorv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "app", Namespace: "team-a"},
		Spec: skiperatorv1alpha1.ApplicationSpec{
			Image:           "image",
			Port:            8080,
			Ingresses:       []string{"app.example.com"},
			RoutingProvider: skiperatorv1alpha1.RoutingProviderStandard,
			RedirectToHTTPS: skiperatorv1alpha1Bool(true),
		},
	}
	r := reconciliation.NewApplicationReconciliation(context.Background(), app, log.NewLogger(), mesh.ModeNone, nil, nil, config.SkiperatorConfig{})

	err := Generate(r)

	require.NoError(t, err)
	require.Len(t, r.GetResources(), 3)

	listenerSet := r.GetResources()[0].(*gatewayapiv1.ListenerSet)
	assert.Equal(t, "team-a", listenerSet.Namespace)
	assert.Equal(t, gatewayapiv1.ObjectName(gwapi.ExternalGatewayName), listenerSet.Spec.ParentRef.Name)
	assert.Equal(t, "app.example.com", string(*listenerSet.Spec.Listeners[1].Hostname))
	assert.Equal(t, gatewayapiv1.ObjectName("team-a-app-ingress-7f92f5cfd8862fd3"), listenerSet.Spec.Listeners[1].TLS.CertificateRefs[0].Name)
	// Namespace-local listeners keep the default route scope (no AllowedRoutes).
	assert.Nil(t, listenerSet.Spec.Listeners[1].AllowedRoutes)

	redirectRoute := r.GetResources()[1].(*gatewayapiv1.HTTPRoute)
	assert.Equal(t, "app-redirect", redirectRoute.Name)
	assert.Equal(t, httpSectionName, *redirectRoute.Spec.ParentRefs[0].SectionName)
	assert.Equal(t, gatewayapiv1.HTTPRouteFilterRequestRedirect, redirectRoute.Spec.Rules[0].Filters[0].Type)

	route := r.GetResources()[2].(*gatewayapiv1.HTTPRoute)
	assert.Equal(t, "team-a", route.Namespace)
	assert.Equal(t, gatewayapiv1.Kind("ListenerSet"), *route.Spec.ParentRefs[0].Kind)
	assert.Equal(t, httpsSectionName, *route.Spec.ParentRefs[0].SectionName)
	assert.Equal(t, gatewayapiv1.ObjectName("app"), route.Spec.Rules[0].BackendRefs[0].Name)
}

func TestApplicationStandardRoutingWithExtraContainerUsesServicePort(t *testing.T) {
	proxyPort := int32(8443)
	app := &skiperatorv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "app", Namespace: "team-a"},
		Spec: skiperatorv1alpha1.ApplicationSpec{
			Image:           "image",
			Port:            8080,
			Ingresses:       []string{"app.example.com"},
			RoutingProvider: skiperatorv1alpha1.RoutingProviderStandard,
			ExtraContainers: []skiperatorv1alpha1.ContainerSpec{
				{Name: "auth-proxy", Image: "proxy:1.0", IngressPort: &proxyPort},
			},
		},
	}
	r := reconciliation.NewApplicationReconciliation(context.Background(), app, log.NewLogger(), mesh.ModeNone, nil, nil, config.SkiperatorConfig{})

	err := Generate(r)

	require.NoError(t, err)
	require.Len(t, r.GetResources(), 2)
	route := r.GetResources()[1].(*gatewayapiv1.HTTPRoute)
	assert.Equal(t, gatewayapiv1.ObjectName("app"), route.Spec.Rules[0].BackendRefs[0].Name)
	assert.Equal(t, gatewayapiv1.PortNumber(8080), *route.Spec.Rules[0].BackendRefs[0].Port)
}

func TestApplicationLegacyRoutingSkipsGatewayAPI(t *testing.T) {
	app := &skiperatorv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "app", Namespace: "team-a"},
		Spec: skiperatorv1alpha1.ApplicationSpec{
			Image:           "image",
			Port:            8080,
			Ingresses:       []string{"app.example.com"},
			RoutingProvider: skiperatorv1alpha1.RoutingProviderLegacy,
		},
	}
	r := reconciliation.NewApplicationReconciliation(context.Background(), app, log.NewLogger(), mesh.ModeNone, nil, nil, config.SkiperatorConfig{})

	err := Generate(r)

	require.NoError(t, err)
	require.Empty(t, r.GetResources())
}

func TestRoutingStandardPathRewrite(t *testing.T) {
	routing := &skiperatorv1alpha1.Routing{
		ObjectMeta: metav1.ObjectMeta{Name: "api", Namespace: "team-a"},
		Spec: skiperatorv1alpha1.RoutingSpec{
			Hostname:        "api.example.com",
			RoutingProvider: skiperatorv1alpha1.RoutingProviderStandard,
			Routes: []skiperatorv1alpha1.Route{
				{TargetApp: "backend", PathPrefix: "/v1", RewriteUri: true, Port: 8080},
			},
		},
	}
	r := reconciliation.NewRoutingReconciliation(context.Background(), routing, log.NewLogger(), mesh.ModeNone, nil, nil)

	err := Generate(r)

	require.NoError(t, err)
	require.Len(t, r.GetResources(), 3)

	listenerSet := r.GetResources()[0].(*gatewayapiv1.ListenerSet)
	assert.Equal(t, "team-a", listenerSet.Namespace)
	assert.Equal(t, gatewayapiv1.ObjectName(gwapi.ExternalGatewayName), listenerSet.Spec.ParentRef.Name)

	redirectRoute := r.GetResources()[1].(*gatewayapiv1.HTTPRoute)
	assert.Equal(t, gwapi.RedirectRouteName(gwapi.RoutingResourcePrefix("api")), redirectRoute.Name)
	assert.Equal(t, httpSectionName, *redirectRoute.Spec.ParentRefs[0].SectionName)
	assert.Equal(t, gatewayapiv1.HTTPRouteFilterRequestRedirect, redirectRoute.Spec.Rules[0].Filters[0].Type)

	route := r.GetResources()[2].(*gatewayapiv1.HTTPRoute)
	assert.Equal(t, httpsSectionName, *route.Spec.ParentRefs[0].SectionName)
	assert.Equal(t, gatewayapiv1.HTTPRouteFilterURLRewrite, route.Spec.Rules[0].Filters[0].Type)
	assert.Equal(t, "/v1", *route.Spec.Rules[0].Matches[0].Path.Value)
	assert.Equal(t, gatewayapiv1.ObjectName("backend"), route.Spec.Rules[0].BackendRefs[0].Name)
	assert.Equal(t, gatewayapiv1.PortNumber(8080), *route.Spec.Rules[0].BackendRefs[0].Port)
}

func TestRoutingLegacyRoutingSkipsGatewayAPI(t *testing.T) {
	routing := &skiperatorv1alpha1.Routing{
		ObjectMeta: metav1.ObjectMeta{Name: "api", Namespace: "team-a"},
		Spec: skiperatorv1alpha1.RoutingSpec{
			Hostname:        "api.example.com",
			RoutingProvider: skiperatorv1alpha1.RoutingProviderLegacy,
			Ownership:       skiperatorv1alpha1.RoutingOwnershipShared,
			Routes: []skiperatorv1alpha1.Route{
				{TargetApp: "backend", PathPrefix: "/v1", Port: 8080},
			},
		},
	}
	r := reconciliation.NewRoutingReconciliation(context.Background(), routing, log.NewLogger(), mesh.ModeNone, nil, nil)

	err := Generate(r)

	require.NoError(t, err)
	require.Empty(t, r.GetResources())
}

func TestApplicationCustomCertificateStaysInIstioGateways(t *testing.T) {
	app := &skiperatorv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "app", Namespace: "team-a"},
		Spec: skiperatorv1alpha1.ApplicationSpec{
			Image:           "image",
			Port:            8080,
			Ingresses:       []string{"app.example.com+custom-tls"},
			RoutingProvider: skiperatorv1alpha1.RoutingProviderStandard,
		},
	}
	r := reconciliation.NewApplicationReconciliation(context.Background(), app, log.NewLogger(), mesh.ModeNone, nil, nil, config.SkiperatorConfig{})

	require.NoError(t, Generate(r))

	var listenerSet *gatewayapiv1.ListenerSet
	var grant *gatewayapiv1.ReferenceGrant
	for _, resource := range r.GetResources() {
		switch typed := resource.(type) {
		case *gatewayapiv1.ListenerSet:
			listenerSet = typed
		case *gatewayapiv1.ReferenceGrant:
			grant = typed
		}
	}

	// The listener stays with the application and reads the certificate across
	// namespaces, so the team does not have to copy the Secret.
	require.NotNil(t, listenerSet)
	certificateRef := listenerSet.Spec.Listeners[1].TLS.CertificateRefs[0]
	assert.Equal(t, gatewayapiv1.ObjectName("custom-tls"), certificateRef.Name)
	require.NotNil(t, certificateRef.Namespace)
	assert.Equal(t, gatewayapiv1.Namespace(gwapi.IstioGatewayNamespace), *certificateRef.Namespace)

	// Gateway API rejects that read without a grant in the target namespace.
	require.NotNil(t, grant)
	assert.Equal(t, gwapi.IstioGatewayNamespace, grant.Namespace)
	assert.Equal(t, gatewayapiv1.Kind("ListenerSet"), grant.Spec.From[0].Kind)
	assert.Equal(t, gatewayapiv1.Namespace("team-a"), grant.Spec.From[0].Namespace)
	assert.Equal(t, gatewayapiv1.Kind("Secret"), grant.Spec.To[0].Kind)
	// The grant names the Secret, so it does not open the other certificates.
	require.NotNil(t, grant.Spec.To[0].Name)
	assert.Equal(t, gatewayapiv1.ObjectName("custom-tls"), *grant.Spec.To[0].Name)
}

func TestApplicationManagedCertificateNeedsNoReferenceGrant(t *testing.T) {
	app := &skiperatorv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "app", Namespace: "team-a"},
		Spec: skiperatorv1alpha1.ApplicationSpec{
			Image:           "image",
			Port:            8080,
			Ingresses:       []string{"app.example.com"},
			RoutingProvider: skiperatorv1alpha1.RoutingProviderStandard,
		},
	}
	r := reconciliation.NewApplicationReconciliation(context.Background(), app, log.NewLogger(), mesh.ModeNone, nil, nil, config.SkiperatorConfig{})

	require.NoError(t, Generate(r))

	for _, resource := range r.GetResources() {
		_, isGrant := resource.(*gatewayapiv1.ReferenceGrant)
		assert.False(t, isGrant, "a managed certificate is issued next to the ListenerSet")
	}
}

func mustNewHost(t *testing.T, hostname string) *commontypes.Host {
	t.Helper()
	host, err := commontypes.NewHost(hostname)
	require.NoError(t, err)
	return host
}

// Two Routings in different namespaces sharing one hostname must resolve to the
// same shared certificate, so they do not flap the shared ListenerSet's cert ref.
func TestRoutingSharedCertificateIsHostnameDerived(t *testing.T) {
	host := mustNewHost(t, "api.kartverket.no")
	a := &skiperatorv1alpha1.Routing{
		ObjectMeta: metav1.ObjectMeta{Name: "team-a-routing", Namespace: "team-a"},
		Spec:       skiperatorv1alpha1.RoutingSpec{Ownership: skiperatorv1alpha1.RoutingOwnershipShared},
	}
	b := &skiperatorv1alpha1.Routing{
		ObjectMeta: metav1.ObjectMeta{Name: "team-b-routing", Namespace: "team-b"},
		Spec:       skiperatorv1alpha1.RoutingSpec{Ownership: skiperatorv1alpha1.RoutingOwnershipShared},
	}

	aName, err := a.GetCertificateName(host)
	require.NoError(t, err)
	bName, err := b.GetCertificateName(host)
	require.NoError(t, err)
	assert.Equal(t, aName, bName)
}

func TestRoutingSharedOwnershipUsesSharedListenerSet(t *testing.T) {
	routing := &skiperatorv1alpha1.Routing{
		ObjectMeta: metav1.ObjectMeta{Name: "api", Namespace: "team-a"},
		Spec: skiperatorv1alpha1.RoutingSpec{
			Hostname:        "API.example.COM",
			RoutingProvider: skiperatorv1alpha1.RoutingProviderStandard,
			Ownership:       skiperatorv1alpha1.RoutingOwnershipShared,
			Routes: []skiperatorv1alpha1.Route{
				{TargetApp: "backend", PathPrefix: "/v1", Port: 8080},
			},
		},
	}
	r := reconciliation.NewRoutingReconciliation(context.Background(), routing, log.NewLogger(), mesh.ModeNone, nil, nil)

	err := Generate(r)

	require.NoError(t, err)
	require.Len(t, r.GetResources(), 3)

	listenerSet := r.GetResources()[0].(*gatewayapiv1.ListenerSet)
	assert.Equal(t, gwapi.IstioGatewayNamespace, listenerSet.Namespace)
	assert.Equal(t, gwapi.SharedListenerSetName("api.example.com"), listenerSet.Name)
	assert.Equal(t, "api.example.com", string(*listenerSet.Spec.Listeners[1].Hostname))

	// The shared HTTPS listener accepts routes from contributor namespaces, but
	// the HTTP listener stays same-namespace (redirect-only, no plain-HTTP
	// backends from teams).
	require.NotNil(t, listenerSet.Spec.Listeners[1].AllowedRoutes)
	require.NotNil(t, listenerSet.Spec.Listeners[1].AllowedRoutes.Namespaces)
	assert.Equal(t, gatewayapiv1.NamespacesFromAll, *listenerSet.Spec.Listeners[1].AllowedRoutes.Namespaces.From)
	require.NotNil(t, listenerSet.Spec.Listeners[0].AllowedRoutes)
	require.NotNil(t, listenerSet.Spec.Listeners[0].AllowedRoutes.Namespaces)
	assert.Equal(t, gatewayapiv1.NamespacesFromSame, *listenerSet.Spec.Listeners[0].AllowedRoutes.Namespaces.From)
	// The TLS cert ref is hostname-derived, identical across all contributors.
	sharedCert, err := routing.GetCertificateName(mustNewHost(t, "api.example.com"))
	require.NoError(t, err)
	assert.Equal(t, gatewayapiv1.ObjectName(sharedCert), listenerSet.Spec.Listeners[1].TLS.CertificateRefs[0].Name)

	redirectRoute := r.GetResources()[1].(*gatewayapiv1.HTTPRoute)
	assert.Equal(t, gwapi.IstioGatewayNamespace, redirectRoute.Namespace)
	assert.Equal(t, gwapi.SharedRedirectRouteName("api.example.com"), redirectRoute.Name)
	assert.Nil(t, redirectRoute.Spec.ParentRefs[0].Namespace)
	assert.Equal(t, []gatewayapiv1.Hostname{"api.example.com"}, redirectRoute.Spec.Hostnames)

	route := r.GetResources()[2].(*gatewayapiv1.HTTPRoute)
	assert.Equal(t, "team-a", route.Namespace)
	require.NotNil(t, route.Spec.ParentRefs[0].Namespace)
	assert.Equal(t, gatewayapiv1.Namespace(gwapi.IstioGatewayNamespace), *route.Spec.ParentRefs[0].Namespace)
	assert.Equal(t, gatewayapiv1.ObjectName(gwapi.SharedListenerSetName("api.example.com")), route.Spec.ParentRefs[0].Name)
	assert.Equal(t, []gatewayapiv1.Hostname{"api.example.com"}, route.Spec.Hostnames)
}

func TestApplyRetriesExpandsStringCodeShorthands(t *testing.T) {
	codes := []intstr.IntOrString{
		intstr.FromString("5xx"),
		intstr.FromString("retriable-4xx"),
		intstr.FromInt32(503),
		intstr.FromString("teapot"),
	}
	attempts := int32(4)
	unsupportedOptions := make(map[string][]string)
	rule := gatewayapiv1.HTTPRouteRule{}

	err := applyRetries(&rule, &istiotypes.Retries{
		Attempts:                 &attempts,
		RetryOnHttpResponseCodes: &codes,
	}, func(field string, value string) {
		unsupportedOptions[field] = append(unsupportedOptions[field], value)
	})

	require.NoError(t, err)
	require.NotNil(t, rule.Retry)
	require.Equal(t, 4, *rule.Retry.Attempts)
	// Sorted and deduplicated: retry.codes is listType=set from Gateway API 1.6,
	// and "5xx" already covers the explicit 503.
	require.Equal(t, []gatewayapiv1.HTTPRouteRetryStatusCode{
		409, 500, 501, 502, 503, 504, 505, 506, 507, 508, 510, 511,
	}, rule.Retry.Codes)
	require.Equal(t, []string{"teapot"}, unsupportedOptions["retryOnHttpResponseCodes"])
}

func TestApplyRetriesMapsPerTryTimeoutToBackendRequest(t *testing.T) {
	timeout := metav1.Duration{Duration: 500 * time.Millisecond}
	unsupportedOptions := make(map[string][]string)
	rule := gatewayapiv1.HTTPRouteRule{}

	err := applyRetries(&rule, &istiotypes.Retries{PerTryTimeout: &timeout}, func(field string, value string) {
		unsupportedOptions[field] = append(unsupportedOptions[field], value)
	})

	require.NoError(t, err)
	require.NotNil(t, rule.Timeouts)
	require.Equal(t, gatewayapiv1.Duration("500ms"), *rule.Timeouts.BackendRequest)
	require.Nil(t, rule.Retry.Backoff)
	require.Empty(t, unsupportedOptions)
}

func TestApplyRetriesReportsInexpressiblePerTryTimeout(t *testing.T) {
	timeout := metav1.Duration{Duration: 500 * time.Microsecond}
	unsupportedOptions := make(map[string][]string)
	rule := gatewayapiv1.HTTPRouteRule{}

	err := applyRetries(&rule, &istiotypes.Retries{PerTryTimeout: &timeout}, func(field string, value string) {
		unsupportedOptions[field] = append(unsupportedOptions[field], value)
	})

	require.NoError(t, err)
	require.Nil(t, rule.Timeouts)
	require.Equal(t, []string{"500\u00b5s"}, unsupportedOptions["perTryTimeout"])
}

func TestGatewayAPIDuration(t *testing.T) {
	for _, tc := range []struct {
		duration time.Duration
		expected gatewayapiv1.Duration
	}{
		{500 * time.Millisecond, "500ms"},
		{time.Minute, "1m"},
		{90 * time.Second, "1m30s"},
		{time.Hour + 2*time.Minute + 3*time.Second + 4*time.Millisecond, "1h2m3s4ms"},
	} {
		got, err := gatewayAPIDuration(tc.duration)
		require.NoError(t, err)
		require.Equal(t, tc.expected, got)
	}

	for _, invalid := range []time.Duration{0, -time.Second, 100 * time.Microsecond} {
		_, err := gatewayAPIDuration(invalid)
		require.Error(t, err)
	}
}

func skiperatorv1alpha1Bool(value bool) *bool {
	return &value
}
