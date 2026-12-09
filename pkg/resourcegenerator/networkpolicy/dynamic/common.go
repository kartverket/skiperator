package dynamic

import (
	"net"
	"slices"
	"strings"

	"github.com/kartverket/skiperator/v2/api/common/podtypes"
	skiperatorv1alpha1 "github.com/kartverket/skiperator/v2/api/v1alpha1"
	"github.com/kartverket/skiperator/v2/pkg/mesh"
	"github.com/kartverket/skiperator/v2/pkg/reconciliation"
	"github.com/kartverket/skiperator/v2/pkg/util"
	v1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func init() {
	multiGenerator.Register(reconciliation.ApplicationType, generateForCommon)
	multiGenerator.Register(reconciliation.JobType, generateForCommon)
}

// TODO fix mess
func generateForCommon(r reconciliation.Reconciliation) error {
	ctxLog := r.GetLogger()
	ctxLog.Debug("Attempting to generate network policy for skipobj", "skipobj", r.GetSKIPObject().GetName())

	object := r.GetSKIPObject()
	name := object.GetName()
	namespace := object.GetNamespace()
	if r.GetType() == reconciliation.JobType {
		name = util.ResourceNameWithKindPostfix(name, object.GetObjectKind().GroupVersionKind().Kind)
	}

	networkPolicy := networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: namespace,
			Name:      name,
		},
	}

	accessPolicy := object.GetCommonSpec().AccessPolicy
	var ingresses []string
	var inboundPort int32
	if r.GetType() == reconciliation.ApplicationType {
		application := object.(*skiperatorv1alpha1.Application)
		ingresses = application.Spec.Ingresses
		// Use the ingress-facing port so gateway and inbound rules match the
		// port that actually receives traffic — an extra container's
		// IngressPort when one fronts the app, otherwise spec.Port.
		inboundPort = int32(application.IngressTargetPort())
	}

	ingressRules := getIngressRules(accessPolicy, ingresses, r.MeshMode(), r.GetSkiperatorConfig().EnableAmbientInterop, namespace, inboundPort)
	egressRules := getEgressRules(accessPolicy, object, r.MeshMode())

	netpolSpec := networkingv1.NetworkPolicySpec{
		PodSelector: metav1.LabelSelector{MatchLabels: util.GetPodAppSelector(name)},
		Ingress:     ingressRules,
		Egress:      egressRules,
		PolicyTypes: getPolicyTypes(ingressRules, egressRules),
	}

	if len(ingressRules) == 0 && len(egressRules) == 0 {
		ctxLog.Debug("No rules for networkpolicy, skipping", "type", r.GetType(), "namespace", namespace)
		return nil
	}

	networkPolicy.Spec = netpolSpec
	r.AddResource(&networkPolicy)
	ctxLog.Debug("Finished generating networkpolicy", "type", r.GetType(), "namespace", namespace)
	return nil
}

func getPolicyTypes(ingressRules []networkingv1.NetworkPolicyIngressRule, egressRules []networkingv1.NetworkPolicyEgressRule) []networkingv1.PolicyType {
	var policyType []networkingv1.PolicyType

	if len(ingressRules) > 0 {
		policyType = append(policyType, networkingv1.PolicyTypeIngress)
	}

	if len(egressRules) > 0 {
		policyType = append(policyType, networkingv1.PolicyTypeEgress)
	}

	return policyType
}

func getCloudSQLEgressRule(skipObject skiperatorv1alpha1.SKIPObject) networkingv1.NetworkPolicyEgressRule {
	return networkingv1.NetworkPolicyEgressRule{
		To: []networkingv1.NetworkPolicyPeer{
			{
				IPBlock: &networkingv1.IPBlock{
					CIDR: skipObject.GetCommonSpec().GCP.CloudSQLProxy.IP + "/32",
				},
			},
		},
		Ports: []networkingv1.NetworkPolicyPort{{
			Port:     util.PointTo(intstr.FromInt(3307)),
			Protocol: util.PointTo(v1.ProtocolTCP),
		}},
	}
}

func getEgressRules(accessPolicy *podtypes.AccessPolicy, skipObject skiperatorv1alpha1.SKIPObject, meshMode mesh.Mode) []networkingv1.NetworkPolicyEgressRule {
	var egressRules []networkingv1.NetworkPolicyEgressRule

	if util.IsCloudSqlProxyEnabled(skipObject.GetCommonSpec().GCP) {
		egressRules = append(egressRules, getCloudSQLEgressRule(skipObject))
	}

	if accessPolicy == nil || accessPolicy.Outbound == nil {
		return egressRules
	}

	for _, rule := range accessPolicy.Outbound.Rules {
		if rule.Ports == nil {
			continue
		}
		egressRules = append(egressRules, getEgressRule(rule, skipObject.GetNamespace(), meshMode.IsEnabled()))
	}

	for _, externalRule := range accessPolicy.Outbound.External {
		if externalRule.Ports == nil || externalRule.Ip == "" || net.ParseIP(externalRule.Ip) == nil {
			continue
		}
		egressRules = append(egressRules, getIPExternalRule(externalRule))
	}

	return egressRules
}

func getIPExternalRule(externalRule podtypes.ExternalRule) networkingv1.NetworkPolicyEgressRule {
	externalRuleForIP := networkingv1.NetworkPolicyEgressRule{
		To: []networkingv1.NetworkPolicyPeer{
			{
				IPBlock: &networkingv1.IPBlock{
					CIDR: externalRule.Ip + "/32",
				},
			},
		},
		Ports: mapExternalPortsToNetworkPolicyPorts(externalRule.Ports),
	}
	return externalRuleForIP
}

func mapExternalPortsToNetworkPolicyPorts(externalPorts []podtypes.ExternalPort) []networkingv1.NetworkPolicyPort {
	var ports []networkingv1.NetworkPolicyPort
	for _, externalPort := range externalPorts {
		ports = append(ports, networkingv1.NetworkPolicyPort{
			Port:     util.PointTo(intstr.FromInt(externalPort.Port)),
			Protocol: util.PointTo(v1.ProtocolTCP),
		})
	}
	return ports
}

// getEgressRule opens the ports of an outbound rule. Pods in the mesh also open
// the HBONE port. Ambient pods send traffic to other pods on that port instead
// of the application port, and sidecars do the same when the destination is an
// ambient pod. The destination's mesh mode is unknown here, so the port is
// opened for every destination the rule selects.
// https://istio.io/latest/docs/ambient/usage/add-workloads/
func getEgressRule(outboundRule podtypes.InternalRule, namespace string, withHBONE bool) networkingv1.NetworkPolicyEgressRule {
	ports := slices.Clone(outboundRule.Ports)
	slices.SortFunc(ports, sortNetPolPorts)
	if withHBONE {
		ports = append(ports, hbonePort())
	}
	egressRuleForOutboundRule := networkingv1.NetworkPolicyEgressRule{
		To: []networkingv1.NetworkPolicyPeer{
			{
				PodSelector: &metav1.LabelSelector{
					MatchLabels: util.GetPodAppSelector(outboundRule.Application),
				},
				NamespaceSelector: getNamespaceSelector(outboundRule, namespace),
			},
		},
		Ports: ports,
	}
	return egressRuleForOutboundRule
}

// TODO Clean up better
func getIngressRules(accessPolicy *podtypes.AccessPolicy, ingresses []string, meshMode mesh.Mode, ambientInterop bool, namespace string, port int32) []networkingv1.NetworkPolicyIngressRule {
	var ingressRules []networkingv1.NetworkPolicyIngressRule

	if len(ingresses) > 0 {
		if hasInternalIngress(ingresses) {
			ingressRules = append(ingressRules, getGatewayIngressRule(true, port, meshMode))
		}

		if hasExternalIngress(ingresses) {
			ingressRules = append(ingressRules, getGatewayIngressRule(false, port, meshMode))
		}
	}

	// Allow grafana-alloy and the k8s-monitoring alloy-metrics to scrape
	if meshMode == mesh.ModeSidecar {
		promScrapeRuleAlloy := networkingv1.NetworkPolicyIngressRule{
			From: []networkingv1.NetworkPolicyPeer{
				{
					NamespaceSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{"kubernetes.io/metadata.name": AlloyAgentNamespace},
					},
					PodSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{
							"app.kubernetes.io/instance": AlloyAgentName,
							"app.kubernetes.io/name":     AlloyAgentName,
						},
					},
				},
				{
					NamespaceSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{"kubernetes.io/metadata.name": AlloyMetricsNamespace},
					},
					PodSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{
							"app.kubernetes.io/instance": AlloyMetricsInstance,
							"app.kubernetes.io/name":     AlloyMetricsName,
						},
					},
				},
			},
			Ports: []networkingv1.NetworkPolicyPort{
				{
					Port: new(mesh.MetricsPortName),
				},
			},
		}

		ingressRules = append(ingressRules, promScrapeRuleAlloy)
	}

	if accessPolicy == nil {
		return ingressRules
	}

	if accessPolicy.Inbound != nil {
		// Ambient pods always receive mesh traffic on the HBONE port. Sidecar pods
		// need it only when ambient sources call them (ambientInterop).
		withHBONE := meshMode == mesh.ModeAmbient || (meshMode == mesh.ModeSidecar && ambientInterop)
		ingressRules = append(ingressRules, getInboundIngressRules(accessPolicy.Inbound.Rules, namespace, port, withHBONE)...)
	}

	return ingressRules
}

// getInboundIngressRules puts all inbound rules without ports into one shared
// ingress rule for the inbound port. Each rule with ports gets its own ingress
// rule that opens the inbound port and the ports of the rule. withHBONE also
// opens the HBONE port next to the inbound port and the ports of each rule.
func getInboundIngressRules(
	inboundRules []podtypes.InternalRule,
	namespace string,
	port int32,
	withHBONE bool,
) []networkingv1.NetworkPolicyIngressRule {
	inboundPorts := getInboundPorts(port, withHBONE)
	// Without an inbound port the shared rule is not port restricted, but a rule
	// with ports still needs the HBONE port next to its own ports.
	portRuleBase := inboundPorts
	if port == 0 && withHBONE {
		portRuleBase = []networkingv1.NetworkPolicyPort{hbonePort()}
	}
	var sharedPeers []networkingv1.NetworkPolicyPeer
	var portRules []networkingv1.NetworkPolicyIngressRule

	for _, inboundRule := range inboundRules {
		peer := getInboundPolicyPeer(inboundRule, namespace)
		if len(inboundRule.Ports) == 0 {
			sharedPeers = append(sharedPeers, peer)
			continue
		}

		portRules = append(portRules, networkingv1.NetworkPolicyIngressRule{
			From:  []networkingv1.NetworkPolicyPeer{peer},
			Ports: append(slices.Clone(portRuleBase), inboundRule.Ports...),
		})
	}

	// The shared rule is kept when there are no rules at all. It then has no
	// sources, so all pods can reach the inbound port, as before this change.
	if len(sharedPeers) == 0 && len(portRules) > 0 {
		return portRules
	}

	sharedRule := networkingv1.NetworkPolicyIngressRule{
		From:  sharedPeers,
		Ports: inboundPorts,
	}
	return append([]networkingv1.NetworkPolicyIngressRule{sharedRule}, portRules...)
}

func getInboundPolicyPeer(inboundRule podtypes.InternalRule, namespace string) networkingv1.NetworkPolicyPeer {
	return networkingv1.NetworkPolicyPeer{
		NamespaceSelector: getNamespaceSelector(inboundRule, namespace),
		PodSelector: &metav1.LabelSelector{
			MatchLabels: map[string]string{"app": inboundRule.Application},
		},
	}
}

func getNamespaceSelector(rule podtypes.InternalRule, appNamespace string) *metav1.LabelSelector {
	if rule.Namespace != "" {
		return &metav1.LabelSelector{
			MatchLabels: map[string]string{"kubernetes.io/metadata.name": rule.Namespace},
		}
	}

	if rule.NamespacesByLabel != nil {
		return &metav1.LabelSelector{
			MatchLabels: rule.NamespacesByLabel,
		}
	}

	return &metav1.LabelSelector{
		MatchLabels: map[string]string{"kubernetes.io/metadata.name": appNamespace},
	}
}

func hasExternalIngress(ingresses []string) bool {
	for _, hostname := range ingresses {
		if !util.IsInternal(hostname) {
			return true
		}
	}

	return false
}

func hasInternalIngress(ingresses []string) bool {
	for _, hostname := range ingresses {
		if util.IsInternal(hostname) {
			return true
		}
	}

	return false
}

func getGatewayIngressRule(isInternal bool, port int32, meshMode mesh.Mode) networkingv1.NetworkPolicyIngressRule {
	return networkingv1.NetworkPolicyIngressRule{
		From: []networkingv1.NetworkPolicyPeer{
			{
				NamespaceSelector: &metav1.LabelSelector{
					MatchLabels: mesh.GatewayNamespaceLabels(),
				},
				PodSelector: &metav1.LabelSelector{
					MatchLabels: mesh.IngressGatewayLabels(isInternal),
				},
			},
		},
		Ports: getInboundPorts(port, meshMode == mesh.ModeAmbient),
	}
}

// getInboundPorts restricts an ingress rule to the port that receives traffic.
// Ambient tunnels mesh traffic to the HBONE port instead of the application
// port, so a pod that receives HBONE traffic must accept both from the same
// sources (withHBONE). A zero port means the rule is not port restricted at all.
// https://istio.io/latest/docs/ambient/usage/networkpolicy/
func getInboundPorts(port int32, withHBONE bool) []networkingv1.NetworkPolicyPort {
	if port == 0 {
		return nil
	}

	ports := []networkingv1.NetworkPolicyPort{{Port: new(intstr.FromInt32(port))}}
	if withHBONE {
		ports = append(ports, hbonePort())
	}

	return ports
}

func hbonePort() networkingv1.NetworkPolicyPort {
	return networkingv1.NetworkPolicyPort{
		Protocol: new(v1.ProtocolTCP),
		Port:     new(mesh.ZtunnelInboundPort),
	}
}

var sortNetPolPorts = func(a networkingv1.NetworkPolicyPort, b networkingv1.NetworkPolicyPort) int {
	switch {
	case a.Port.Type != b.Port.Type:
		// different types, can't compare
		return 0
	case a.Port.Type == intstr.String && b.Port.Type == intstr.String:
		// lexicographical order
		return strings.Compare(a.Port.StrVal, b.Port.StrVal)
	case a.Port.IntValue() < b.Port.IntValue():
		return -1
	case a.Port.IntValue() > b.Port.IntValue():
		return 1
	default:
		// we should never be here ¯\_(ツ)_/¯
		return 0
	}
}
