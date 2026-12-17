package job

import (
	"context"
	"testing"

	skiperatorv1beta1 "github.com/kartverket/skiperator/v2/api/v1beta1"
	"github.com/kartverket/skiperator/v2/internal/config"
	"github.com/kartverket/skiperator/v2/pkg/log"
	"github.com/kartverket/skiperator/v2/pkg/mesh"
	"github.com/kartverket/skiperator/v2/pkg/reconciliation"
	"github.com/stretchr/testify/assert"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestJobPodSettingsNodeSelectorAndTolerations(t *testing.T) {
	nodeSelector := map[string]string{"kubernetes.io/arch": "amd64"}
	tolerations := []corev1.Toleration{
		{
			Key:      "dedicated",
			Operator: corev1.TolerationOpEqual,
			Value:    "gpu",
			Effect:   corev1.TaintEffectNoSchedule,
		},
	}

	skipJob := &skiperatorv1beta1.SKIPJob{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-job",
			Namespace: "test",
		},
		Spec: skiperatorv1beta1.SKIPJobSpec{
			Image:         "image",
			Priority:      "medium",
			RestartPolicy: new(corev1.RestartPolicyNever),
			PodSettings: &skiperatorv1beta1.PodSettings{
				TerminationGracePeriodSeconds: 30,
				NodeSelector:                  nodeSelector,
				Tolerations:                   tolerations,
			},
		},
	}
	skipJob.FillDefaultSpec()

	r := reconciliation.NewJobReconciliation(context.TODO(), skipJob, log.NewLogger(), mesh.ModeNone, nil, config.SkiperatorConfig{})

	err := Generate(r)

	assert.Nil(t, err)
	assert.Len(t, r.GetResources(), 1)
	batchJob := r.GetResources()[0].(*batchv1.Job)
	assert.Equal(t, nodeSelector, batchJob.Spec.Template.Spec.NodeSelector)
	assert.Equal(t, tolerations, batchJob.Spec.Template.Spec.Tolerations)
}

func TestCronJobPodSettingsNodeSelectorAndTolerations(t *testing.T) {
	nodeSelector := map[string]string{"nodepool": "batch"}
	tolerations := []corev1.Toleration{
		{
			Key:               "batch",
			Operator:          corev1.TolerationOpExists,
			Effect:            corev1.TaintEffectNoExecute,
			TolerationSeconds: new(int64(60)),
		},
	}

	skipJob := &skiperatorv1beta1.SKIPJob{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-cronjob",
			Namespace: "test",
		},
		Spec: skiperatorv1beta1.SKIPJobSpec{
			Cron: &skiperatorv1beta1.CronSettings{
				Schedule: "0 * * * *",
			},
			Image:         "image",
			Priority:      "medium",
			RestartPolicy: new(corev1.RestartPolicyNever),
			PodSettings: &skiperatorv1beta1.PodSettings{
				TerminationGracePeriodSeconds: 30,
				NodeSelector:                  nodeSelector,
				Tolerations:                   tolerations,
			},
		},
	}
	skipJob.FillDefaultSpec()

	r := reconciliation.NewJobReconciliation(context.TODO(), skipJob, log.NewLogger(), mesh.ModeNone, nil, config.SkiperatorConfig{})

	err := Generate(r)

	assert.Nil(t, err)
	assert.Len(t, r.GetResources(), 1)
	cronJob := r.GetResources()[0].(*batchv1.CronJob)
	assert.Equal(t, nodeSelector, cronJob.Spec.JobTemplate.Spec.Template.Spec.NodeSelector)
	assert.Equal(t, tolerations, cronJob.Spec.JobTemplate.Spec.Template.Spec.Tolerations)
}
