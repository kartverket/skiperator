package serviceaccount

import (
	"fmt"

	skiperatorv1beta1 "github.com/kartverket/skiperator/v2/api/v1beta1"
	"github.com/kartverket/skiperator/v2/pkg/reconciliation"
	"github.com/kartverket/skiperator/v2/pkg/util"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func init() {
	multiGenerator.Register(reconciliation.JobType, generateForSKIPJob)
}

func generateForSKIPJob(r reconciliation.Reconciliation) error {
	ctxLog := r.GetLogger()
	ctxLog.Debug("Attempting to generate service account for skipjob", "skipjob", r.GetSKIPObject().GetName())

	skipJob, ok := r.GetSKIPObject().(*skiperatorv1beta1.SKIPJob)
	if !ok {
		return fmt.Errorf("failed to cast object to skipjob")
	}

	serviceAccount := corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Namespace: skipJob.Namespace, Name: skipJob.KindPostFixedName()}}

	if util.IsCloudSqlProxyEnabled(skipJob.Spec.GCP) {
		setGCPSAAnnotation(&serviceAccount, skipJob.Spec.GCP.CloudSQLProxy.ServiceAccount)
	} else if util.GCPServiceAccountInUse(skipJob.Spec.GCP) {
		setGCPSAAnnotation(&serviceAccount, skipJob.Spec.GCP.Auth.ServiceAccount)
	}

	r.AddResource(&serviceAccount)
	ctxLog.Debug("Finished generating service account for skipjob", "skipjob", skipJob.Name)
	return nil
}
