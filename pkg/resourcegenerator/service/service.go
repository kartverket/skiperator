package service

import (
	"fmt"
	"strings"

	"github.com/kartverket/skiperator/v2/api/common/podtypes"
	skiperatorv1alpha1 "github.com/kartverket/skiperator/v2/api/v1alpha1"
	"github.com/kartverket/skiperator/v2/pkg/mesh"
	"github.com/kartverket/skiperator/v2/pkg/reconciliation"
	"github.com/kartverket/skiperator/v2/pkg/resourcegenerator/resourceutils"
	"github.com/kartverket/skiperator/v2/pkg/resourcegenerator/statefulset"
	"github.com/kartverket/skiperator/v2/pkg/util"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

const defaultPortName = "http"

var defaultPrometheusPort = corev1.ServicePort{
	Name:       mesh.MetricsPortName.StrVal,
	Protocol:   corev1.ProtocolTCP,
	Port:       mesh.MetricsPortNumber.IntVal,
	TargetPort: mesh.MetricsPortNumber,
}

func Generate(r reconciliation.Reconciliation) error {
	ctxLog := r.GetLogger()
	if r.GetType() != reconciliation.ApplicationType {
		err := &reconciliation.SubResourceError{Message: "Unsupported type in service resource", WrapErr: fmt.Errorf("unsupported type %s in service resource", r.GetType()), Reason: reconciliation.UnsupportedTypeResource}
		return err
	}
	application, ok := r.GetSKIPObject().(*skiperatorv1alpha1.Application)
	if !ok {
		err := &reconciliation.SubResourceError{Message: "Failed to generate service resource", WrapErr: fmt.Errorf("failed to cast resource to application"), Reason: reconciliation.InternalError}
		return err
	}
	ctxLog.Debug("Attempting to create service for application", "application", application.Name)

	service := corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: application.Namespace, Name: application.Name}}
	service.Labels = util.GetPodAppSelector(application.Name)
	service.Labels["app.kubernetes.io/version"] = resourceutils.HumanReadableVersion(&ctxLog, application.Spec.Image)

	// If an extra container fronts the application's ingress traffic (e.g. an
	// auth proxy), route the Service's target port to that container's port
	// while keeping the external port at spec.port.
	ports := append(getAdditionalPorts(application.Spec.AdditionalPorts), getServicePort(application.Spec.Port, application.IngressTargetPort(), application.Spec.AppProtocol))
	if r.IsSidecarEnabled() {
		ports = append(ports, defaultPrometheusPort)
	}

	service.Spec = corev1.ServiceSpec{
		Selector: util.GetPodAppSelector(application.Name),
		Type:     corev1.ServiceTypeClusterIP,
		Ports:    ports,
	}

	ctxLog.Debug("created service manifest for application", "application", application.Name)

	r.AddResource(&service)

	if application.IsStateful() {
		// statefulset needs headless service
		// https://kubernetes.io/docs/concepts/workloads/controllers/statefulset/#limitations
		headless := corev1.Service{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: application.Namespace,
				Name:      statefulset.HeadlessServiceName(application.Name),
			},
			Spec: corev1.ServiceSpec{
				ClusterIP:                corev1.ClusterIPNone,
				Selector:                 util.GetPodAppSelector(application.Name),
				Ports:                    ports,
				PublishNotReadyAddresses: true,
			},
		}
		r.AddResource(&headless)
		ctxLog.Debug("created headless service manifest for stateful application", "application", application.Name)
	}

	return nil
}

func getAdditionalPorts(additionalPorts []podtypes.InternalPort) []corev1.ServicePort {
	var ports []corev1.ServicePort

	for _, p := range additionalPorts {
		ports = append(ports, corev1.ServicePort{
			Name:       p.Name,
			Port:       p.Port,
			Protocol:   p.Protocol,
			TargetPort: intstr.FromInt32(p.Port),
		})
	}

	return ports
}

func getServicePort(port int, targetPort int, appProtocol string) corev1.ServicePort {
	var resolvedProtocol = corev1.ProtocolTCP
	if strings.ToLower(appProtocol) == "udp" {
		resolvedProtocol = corev1.ProtocolUDP
	}

	var resolvedAppProtocol = appProtocol
	if len(resolvedAppProtocol) == 0 {
		resolvedAppProtocol = "http"
	} else if port == 5432 {
		// Legacy postgres hack
		resolvedAppProtocol = "tcp"
	}

	return corev1.ServicePort{
		Name:        defaultPortName,
		Protocol:    resolvedProtocol,
		AppProtocol: &resolvedAppProtocol,
		Port:        int32(port),
		TargetPort:  intstr.FromInt(targetPort),
	}
}
