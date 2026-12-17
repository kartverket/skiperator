package deployment

import (
	"context"
	"testing"

	"github.com/kartverket/skiperator/v2/api/v1alpha1"
	"github.com/kartverket/skiperator/v2/internal/config"
	"github.com/kartverket/skiperator/v2/pkg/log"
	"github.com/kartverket/skiperator/v2/pkg/mesh"
	"github.com/kartverket/skiperator/v2/pkg/reconciliation"
	"github.com/kartverket/skiperator/v2/pkg/testutil"
	"github.com/kartverket/skiperator/v2/pkg/util"
	"github.com/stretchr/testify/assert"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
)

func TestDeploymentMinimalAppShouldHaveLabels(t *testing.T) {
	// Setup
	r := testutil.GetTestMinimalAppReconciliation()
	// Test
	err := Generate(r)

	// Assert
	assert.Nil(t, err)
	assert.Equal(t, 1, len(r.GetResources()))
	depl := r.GetResources()[0].(*appsv1.Deployment)
	appLabel := map[string]string{"app": "minimal"}
	assert.Equal(t, appLabel["app"], depl.Spec.Selector.MatchLabels["app"])
	assert.Equal(t, appLabel["app"], depl.Spec.Template.Labels["app"])
}

func TestHPAReplicasIsZero(t *testing.T) {
	// Setup
	r := testutil.GetTestMinimalAppReconciliation()
	r.GetSKIPObject().(*v1alpha1.Application).Spec.Replicas = &apiextensionsv1.JSON{Raw: []byte(`{"min": 0, "max": 0, "targetCpuUtilization": 200, "targetMemoryUtilization": 200}`)}
	// Test
	err := Generate(r)

	// Assert
	assert.Nil(t, err)
	depl := r.GetResources()[0].(*appsv1.Deployment)
	assert.Equal(t, depl.Spec.Replicas, util.PointTo(int32(0)))
}

func TestDeploymentPodSettingsNodeSelectorAndTolerations(t *testing.T) {
	app := testutil.GetTestMinimalAppReconciliation().GetSKIPObject().(*v1alpha1.Application)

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
	depl := r.GetResources()[0].(*appsv1.Deployment)
	assert.Equal(t, nodeSelector, depl.Spec.Template.Spec.NodeSelector)
	assert.Equal(t, tolerations, depl.Spec.Template.Spec.Tolerations)
}
