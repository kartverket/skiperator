package pdb

import (
	"fmt"

	skiperatorv1alpha1 "github.com/kartverket/skiperator/v2/api/v1alpha1"
	"github.com/kartverket/skiperator/v2/pkg/k8sfeatures"
	"github.com/kartverket/skiperator/v2/pkg/reconciliation"
	"github.com/kartverket/skiperator/v2/pkg/util"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func Generate(r reconciliation.Reconciliation) error {
	ctxLog := r.GetLogger()
	if r.GetType() != reconciliation.ApplicationType {
		err := &reconciliation.SubResourceError{Message: "Unsupported type in pod disruption budget", WrapErr: fmt.Errorf("unsupported type %s in pod disruption budget", r.GetType()), Reason: reconciliation.UnsupportedTypeResource}
		return err
	}
	application, ok := r.GetSKIPObject().(*skiperatorv1alpha1.Application)
	if !ok {
		err := &reconciliation.SubResourceError{Message: "Failed to generate pod disruption budget", WrapErr: fmt.Errorf("failed to cast resource to application"), Reason: reconciliation.InternalError}
		return err
	}
	ctxLog.Debug("Attempting to generate pdb for application", "application", application.Name)

	pdb := policyv1.PodDisruptionBudget{ObjectMeta: metav1.ObjectMeta{Namespace: application.Namespace, Name: application.Name}}

	// Determine the number of replicas first
	var minReplicas uint
	if replicas, err := skiperatorv1alpha1.GetStaticReplicas(application.Spec.Replicas); err == nil {
		minReplicas = replicas
	} else if replicasStruct, err := skiperatorv1alpha1.GetScalingReplicas(application.Spec.Replicas); err == nil {
		minReplicas = replicasStruct.Min
	} else {
		err := &reconciliation.SubResourceError{Message: "Failed to get replicas from application spec", WrapErr: err, Reason: reconciliation.InternalError}
		return err
	}

	// If replicas is 0, forcibly disable PDB regardless of enablePDB value
	if minReplicas == 0 {
		ctxLog.Info("Skipping PDB generation because replicas is 0", "application", application.Name)
		return nil
	}

	// Otherwise, use the enablePDB logic as before
	if application.Spec.EnablePDB != nil && *application.Spec.EnablePDB {
		if application.IsStateful() {
			if minReplicas < 2 {
				ctxLog.Info("Skipping PDB for stateful application with <2 replicas", "application", application.Name)
				return nil
			}
			pdb.Spec = policyv1.PodDisruptionBudgetSpec{
				Selector: &metav1.LabelSelector{
					MatchLabels: util.GetPodAppSelector(application.Name),
				},
				// maxUnavailable=1, only replace one at a time
				MaxUnavailable: new(intstr.FromInt32(1)),
			}
		} else {
			pdb.Spec = policyv1.PodDisruptionBudgetSpec{
				Selector: &metav1.LabelSelector{
					MatchLabels: util.GetPodAppSelector(application.Name),
				},
				MinAvailable: determineMinAvailable(minReplicas),
			}
		}

		if k8sfeatures.EnhancedPDBAvailable() {
			pdb.Spec.UnhealthyPodEvictionPolicy = new(policyv1.AlwaysAllow)
		}
		r.AddResource(&pdb)
	}

	return nil
}

func determineMinAvailable(replicasAvailable uint) *intstr.IntOrString {
	var value intstr.IntOrString

	if replicasAvailable > 1 {
		value = intstr.FromString("50%")
	} else {
		value = intstr.FromInt32(0)
	}

	return &value
}
