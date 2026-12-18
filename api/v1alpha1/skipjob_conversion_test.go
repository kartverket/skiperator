package v1alpha1

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/kartverket/skiperator/v2/api/v1beta1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/validation"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/yaml"
)

func TestSKIPJobConversionPreservesPodSettings(t *testing.T) {
	alpha := &SKIPJob{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-job",
			Namespace: "test-ns",
		},
		Spec: SKIPJobSpec{
			Container: ContainerSettings{
				Image:    "image:1.0",
				Priority: "medium",
				PodSettings: &PodSettings{
					Annotations:                         map[string]string{"example.com/key": "val"},
					TerminationGracePeriodSeconds:       45,
					DisablePodSpreadTopologyConstraints: true,
					NodeSelector:                        map[string]string{"kubernetes.io/arch": "amd64"},
					Tolerations: []corev1.Toleration{
						{
							Key:               "dedicated",
							Operator:          corev1.TolerationOpEqual,
							Value:             "gpu",
							Effect:            corev1.TaintEffectNoSchedule,
							TolerationSeconds: new(int64(60)),
						},
					},
				},
			},
		},
	}

	var beta v1beta1.SKIPJob
	require.NoError(t, alpha.ConvertTo(&beta))
	assert.Equal(t, alpha.Spec.Container.PodSettings, beta.Spec.PodSettings)

	var roundTripped SKIPJob
	require.NoError(t, roundTripped.ConvertFrom(&beta))
	assert.Equal(t, alpha.Spec.Container.PodSettings, roundTripped.Spec.Container.PodSettings)
}

func TestGeneratedCRDsAreValid(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, apiextensions.AddToScheme(scheme))
	require.NoError(t, apiextensionsv1.AddToScheme(scheme))

	crdFiles := []string{
		filepath.Join("..", "..", "config", "crd", "skiperator.kartverket.no_applications.yaml"),
		filepath.Join("..", "..", "config", "crd", "skiperator.kartverket.no_skipjobs.yaml"),
	}

	for _, crdFile := range crdFiles {
		t.Run(filepath.Base(crdFile), func(t *testing.T) {
			raw, err := os.ReadFile(crdFile)
			require.NoError(t, err)

			var v1CRD apiextensionsv1.CustomResourceDefinition
			require.NoError(t, yaml.Unmarshal(raw, &v1CRD))
			apiextensionsv1.SetObjectDefaults_CustomResourceDefinition(&v1CRD)

			var internalCRD apiextensions.CustomResourceDefinition
			require.NoError(t, scheme.Convert(&v1CRD, &internalCRD, nil))

			errs := validation.ValidateCustomResourceDefinition(context.Background(), &internalCRD)
			assert.Empty(t, errs)

			for _, version := range v1CRD.Spec.Versions {
				props := version.Schema.OpenAPIV3Schema.Properties["spec"].Properties
				var podSettings apiextensionsv1.JSONSchemaProps
				if containerProp, hasContainer := props["container"]; hasContainer {
					podSettings = containerProp.Properties["podSettings"]
				} else {
					podSettings = props["podSettings"]
				}
				assert.Contains(t, podSettings.Properties, "nodeSelector", "version %s missing nodeSelector", version.Name)
				assert.Contains(t, podSettings.Properties, "tolerations", "version %s missing tolerations", version.Name)
			}

			if v1CRD.Name == "skipjobs.skiperator.kartverket.no" && assert.NotNil(t, v1CRD.Spec.Conversion) {
				assert.Equal(t, apiextensionsv1.WebhookConverter, v1CRD.Spec.Conversion.Strategy)
			}
		})
	}
}
