package peerauthentication

import (
	"fmt"

	skiperatorv1alpha1 "github.com/kartverket/skiperator/v2/api/v1alpha1"
	"github.com/kartverket/skiperator/v2/pkg/reconciliation"
	"github.com/kartverket/skiperator/v2/pkg/util"
	securityv1api "istio.io/api/security/v1"
	typev1beta1 "istio.io/api/type/v1beta1"
	securityv1 "istio.io/client-go/pkg/apis/security/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func Generate(r reconciliation.Reconciliation) error {
	ctxLog := r.GetLogger()
	if r.GetType() != reconciliation.ApplicationType {
		err := &reconciliation.SubResourceError{Message: "Unsupported type in peer authentication", WrapErr: fmt.Errorf("unsupported type %s in peer authentication", r.GetType()), Reason: reconciliation.UnsupportedTypeResource}
		return err
	}
	application, ok := r.GetSKIPObject().(*skiperatorv1alpha1.Application)
	if !ok {
		err := &reconciliation.SubResourceError{Message: "Failed to generate peer authentication", WrapErr: fmt.Errorf("failed to cast resource to application"), Reason: reconciliation.InternalError}
		return err
	}
	ctxLog.Debug("Attempting to generate peer authentication for application", "application", application.Name)

	peerAuthentication := securityv1.PeerAuthentication{ObjectMeta: metav1.ObjectMeta{Namespace: application.Namespace, Name: application.Name}}

	peerAuthentication.Spec = securityv1api.PeerAuthentication{
		Selector: &typev1beta1.WorkloadSelector{
			MatchLabels: util.GetPodAppSelector(application.Name),
		},
		Mtls: &securityv1api.PeerAuthentication_MutualTLS{
			Mode: securityv1api.PeerAuthentication_MutualTLS_STRICT,
		},
	}

	ctxLog.Debug("Finished generating peer authentication for application", "application", application.Name)

	r.AddResource(&peerAuthentication)

	return nil
}
