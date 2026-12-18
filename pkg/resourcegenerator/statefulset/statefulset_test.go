package statefulset

import (
	"context"
	"testing"

	"github.com/kartverket/skiperator/v2/api/v1alpha1"
	"github.com/kartverket/skiperator/v2/internal/config"
	"github.com/kartverket/skiperator/v2/pkg/log"
	"github.com/kartverket/skiperator/v2/pkg/mesh"
	"github.com/kartverket/skiperator/v2/pkg/reconciliation"
	"github.com/kartverket/skiperator/v2/pkg/testutil"
	"github.com/stretchr/testify/assert"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
)

func TestStatefulSetPodSettingsNodeSelectorAndTolerations(t *testing.T) {
	app := testutil.GetTestMinimalAppReconciliation().GetSKIPObject().(*v1alpha1.Application)
	app.Spec.Stateful = &v1alpha1.StatefulSpec{Enabled: true}
	app.Spec.Replicas = nil
	app.FillDefaultsSpec()

	nodeSelector := map[string]string{"kubernetes.io/arch": "amd64"}
	tolerations := []corev1.Toleration{
		{
			Key:      "dedicated",
			Operator: corev1.TolerationOpEqual,
			Value:    "gpu",
			Effect:   corev1.TaintEffectNoSchedule,
		},
	}
	app.Spec.PodSettings = &v1alpha1.PodSettings{
		TerminationGracePeriodSeconds: 30,
		NodeSelector:                  nodeSelector,
		Tolerations:                   tolerations,
	}

	r := reconciliation.NewApplicationReconciliation(context.TODO(), app, log.NewLogger(), mesh.ModeNone, nil, nil, config.SkiperatorConfig{EnableLocallyBuiltImages: true})

	err := Generate(r)

	assert.Nil(t, err)
	assert.Len(t, r.GetResources(), 1)
	sts := r.GetResources()[0].(*appsv1.StatefulSet)
	assert.Equal(t, nodeSelector, sts.Spec.Template.Spec.NodeSelector)
	assert.Equal(t, tolerations, sts.Spec.Template.Spec.Tolerations)
}
