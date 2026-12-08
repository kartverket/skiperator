package serviceentry

import (
	"errors"
	"fmt"
	"strings"

	"github.com/kartverket/skiperator/v2/api/common/podtypes"
	skiperatorv1alpha1 "github.com/kartverket/skiperator/v2/api/v1alpha1"
	"github.com/kartverket/skiperator/v2/pkg/mesh"
	"github.com/kartverket/skiperator/v2/pkg/reconciliation"
	"github.com/kartverket/skiperator/v2/pkg/util"
	networkingv1api "istio.io/api/networking/v1"
	networkingv1 "istio.io/client-go/pkg/apis/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func Generate(r reconciliation.Reconciliation) error {
	if r.GetType() == reconciliation.ApplicationType || r.GetType() == reconciliation.JobType {
		return getServiceEntries(r)
	} else {
		err := &reconciliation.SubResourceError{Message: "Unsupported type in service entry", WrapErr: fmt.Errorf("unsupported type %s in service entry", r.GetType()), Reason: reconciliation.UnsupportedTypeResource}
		return err
	}
}

func getServiceEntries(r reconciliation.Reconciliation) error {
	ctxLog := r.GetLogger()
	ctxLog.Debug("Attempting to generate service entries", "type", r.GetType())

	object := r.GetSKIPObject()
	accessPolicy := object.GetCommonSpec().AccessPolicy.DeepCopy()
	accessPolicy, err := setCloudSqlRule(accessPolicy, object)

	if err != nil {
		err := &reconciliation.SubResourceError{Message: "Could not set Cloud SQL Rules for Service Entry", WrapErr: err, Reason: reconciliation.InternalError}
		return err
	}

	if accessPolicy != nil && accessPolicy.Outbound != nil {
		for _, rule := range (*accessPolicy).Outbound.External {
			if len(rule.Host) == 0 {
				ctxLog.Error(nil, "hostname is missing in external rule, refusing ServiceEntry generation", "rule", rule)
				continue
			}

			serviceEntryName := fmt.Sprintf("%s-egress-%x", object.GetName(), util.GenerateHashFromName(rule.Host))

			objectKind := object.GetObjectKind().GroupVersionKind().Kind

			switch object.(type) {
			case *skiperatorv1alpha1.Application:
				break
			default:
				serviceEntryName = fmt.Sprintf("%v-%v", strings.ToLower(objectKind), serviceEntryName)
			}

			ports, err := getPorts(rule.Ports, rule.Ip)
			if err != nil {
				err := &reconciliation.SubResourceError{Message: "Could not set port for Service Entry", WrapErr: err, Reason: reconciliation.InternalError}
				return err
			}

			resolution, addresses, endpoints, err := getServiceEntryEndpointData(rule.Host, rule.Ip, ports)
			if err != nil {
				err := &reconciliation.SubResourceError{Message: "Could not set endpoint data for Service Entry", WrapErr: err, Reason: reconciliation.InternalError}
				return err
			}

			serviceEntry := networkingv1.ServiceEntry{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: object.GetNamespace(),
					Name:      serviceEntryName,
				},
				Spec: networkingv1api.ServiceEntry{
					// Avoid leaking service entry to other namespaces
					ExportTo:   []string{".", mesh.SystemNamespace, mesh.GatewayNamespace},
					Hosts:      []string{rule.Host},
					Resolution: resolution,
					Addresses:  addresses,
					Endpoints:  endpoints,
					Ports:      ports,
				},
			}

			r.AddResource(&serviceEntry)
		}
	}

	ctxLog.Debug("Finished generating service entries for type", "type", r.GetType(), "name", object.GetName())
	return nil
}

func getPorts(externalPorts []podtypes.ExternalPort, ruleIP string) ([]*networkingv1api.ServicePort, error) {
	var ports []*networkingv1api.ServicePort

	if len(externalPorts) == 0 {
		ports = append(ports, &networkingv1api.ServicePort{
			Name:     "https",
			Number:   uint32(443),
			Protocol: "HTTPS",
		})

		return ports, nil
	}

	for _, port := range externalPorts {
		if ruleIP == "" && port.Protocol == "TCP" {
			errorMessage := fmt.Sprintf("static IP must be set for TCP port, found IP: %v", ruleIP)
			return nil, errors.New(errorMessage)
		}

		ports = append(ports, &networkingv1api.ServicePort{
			Name:     port.Name,
			Number:   uint32(port.Port),
			Protocol: port.Protocol,
		})

	}

	return ports, nil
}

func getServiceEntryEndpointData(host string, ip string, ports []*networkingv1api.ServicePort) (networkingv1api.ServiceEntry_Resolution, []string, []*networkingv1api.WorkloadEntry, error) {
	if ip != "" {
		return networkingv1api.ServiceEntry_STATIC, []string{ip}, []*networkingv1api.WorkloadEntry{{Address: ip}}, nil
	}

	if isWildcardHost(host) {
		if hasTCPPort(ports) {
			return networkingv1api.ServiceEntry_NONE, nil, nil, errors.New("static IP must be set for TCP port with wildcard host")
		}

		return networkingv1api.ServiceEntry_NONE, nil, nil, nil
	}

	return networkingv1api.ServiceEntry_DNS, nil, nil, nil
}

func isWildcardHost(host string) bool {
	return strings.HasPrefix(host, "*.")
}

func hasTCPPort(ports []*networkingv1api.ServicePort) bool {
	for _, port := range ports {
		if port.Protocol == "TCP" {
			return true
		}
	}

	return false
}

func setCloudSqlRule(accessPolicy *podtypes.AccessPolicy, object skiperatorv1alpha1.SKIPObject) (*podtypes.AccessPolicy, error) {
	if !util.IsCloudSqlProxyEnabled(object.GetCommonSpec().GCP) {
		return accessPolicy, nil
	}

	if object.GetCommonSpec().GCP.CloudSQLProxy.IP == "" {
		return nil, errors.New("cloud sql proxy IP is not set")
	}

	// The istio validation webhook will reject the service entry if the host is not a valid DNS name, such as an IP address.
	// So we generate something that will not crash with other apps in the same namespace.
	externalRule := &podtypes.ExternalRule{
		Host:  fmt.Sprintf("%s-%x.cloudsql", object.GetName(), util.GenerateHashFromName(object.GetCommonSpec().Image)),
		Ip:    object.GetCommonSpec().GCP.CloudSQLProxy.IP,
		Ports: []podtypes.ExternalPort{{Name: "cloudsqlproxy", Port: 3307, Protocol: "TCP"}},
	}

	if accessPolicy == nil {
		accessPolicy = &podtypes.AccessPolicy{}
	}

	if accessPolicy.Outbound == nil {
		accessPolicy.Outbound = &podtypes.OutboundPolicy{}
	}

	accessPolicy.Outbound.External = append(accessPolicy.Outbound.External, *externalRule)

	return accessPolicy, nil
}
