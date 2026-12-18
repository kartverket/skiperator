package pod

import (
	"testing"

	"github.com/kartverket/skiperator/v2/api/common/podtypes"
	"github.com/stretchr/testify/assert"
	corev1 "k8s.io/api/core/v1"
)

func TestCreateExtraContainers_SplitsByType(t *testing.T) {
	specs := []podtypes.ContainerSpec{
		{Name: "logging-agent", Image: "logging:1.0"},
		{Name: "config-loader", Image: "loader:1.0", Type: podtypes.ContainerTypeInit},
	}

	sidecars, initContainers, _ := CreateExtraContainers(specs, PodOpts{})

	assert.Len(t, sidecars, 1)
	assert.Equal(t, "logging-agent", sidecars[0].Name)
	assert.Nil(t, sidecars[0].RestartPolicy)

	assert.Len(t, initContainers, 1)
	assert.Equal(t, "config-loader", initContainers[0].Name)
	if assert.NotNil(t, initContainers[0].RestartPolicy) {
		assert.Equal(t, corev1.ContainerRestartPolicyAlways, *initContainers[0].RestartPolicy)
	}
}

func TestCreateExtraContainers_EnforcesSecurityContext(t *testing.T) {
	sidecars, _, _ := CreateExtraContainers([]podtypes.ContainerSpec{
		{Name: "side", Image: "side:1.0"},
	}, PodOpts{})

	sc := sidecars[0].SecurityContext
	if assert.NotNil(t, sc) {
		assert.False(t, *sc.AllowPrivilegeEscalation)
		assert.True(t, *sc.ReadOnlyRootFilesystem)
		assert.True(t, *sc.RunAsNonRoot)
		assert.Contains(t, sc.Capabilities.Drop, corev1.Capability("ALL"))
	}
}

func TestCreateExtraContainers_NetBindServiceOnlyForPrivilegedPorts(t *testing.T) {
	specs := []podtypes.ContainerSpec{
		{Name: "high-port", Image: "x:1.0", AdditionalPorts: []podtypes.InternalPort{{Name: "p", Port: 8443}}},
		{Name: "no-port", Image: "x:1.0"},
		{Name: "low-port", Image: "x:1.0", AdditionalPorts: []podtypes.InternalPort{{Name: "p", Port: 443}}},
	}

	sidecars, _, _ := CreateExtraContainers(specs, PodOpts{})

	byName := map[string]corev1.Container{}
	for _, c := range sidecars {
		byName[c.Name] = c
	}

	assert.NotContains(t, byName["high-port"].SecurityContext.Capabilities.Add, corev1.Capability("NET_BIND_SERVICE"))
	assert.NotContains(t, byName["no-port"].SecurityContext.Capabilities.Add, corev1.Capability("NET_BIND_SERVICE"))
	assert.Contains(t, byName["low-port"].SecurityContext.Capabilities.Add, corev1.Capability("NET_BIND_SERVICE"))
}

func TestCreateExtraContainers_VolumesDedupedByAppendUniqueVolumes(t *testing.T) {
	specs := []podtypes.ContainerSpec{
		{Name: "a", Image: "a:1.0", FilesFrom: []podtypes.FilesFrom{{MountPath: "/etc/cfg", ConfigMap: "shared"}}},
		{Name: "b", Image: "b:1.0", FilesFrom: []podtypes.FilesFrom{{MountPath: "/etc/cfg", ConfigMap: "shared"}}},
	}

	_, _, volumes := CreateExtraContainers(specs, PodOpts{})

	// Merging through AppendUniqueVolumes (as the deployment/statefulset callers
	// do) is the single dedup point across the whole pod.
	merged := AppendUniqueVolumes(nil, volumes...)

	names := map[string]int{}
	for _, v := range merged {
		names[v.Name]++
	}
	for name, count := range names {
		assert.Equalf(t, 1, count, "volume %q duplicated", name)
	}
	assert.Equal(t, 1, names["cm-shared"])
}

func TestCreateExtraContainers_Empty(t *testing.T) {
	sidecars, initContainers, volumes := CreateExtraContainers(nil, PodOpts{})
	assert.Empty(t, sidecars)
	assert.Empty(t, initContainers)
	assert.Empty(t, volumes)
}

func TestCreateExtraContainers_ImagePullPolicyFromOpts(t *testing.T) {
	specs := []podtypes.ContainerSpec{{Name: "side", Image: "side:1.0"}}

	remote, _, _ := CreateExtraContainers(specs, PodOpts{})
	assert.Equal(t, corev1.PullAlways, remote[0].ImagePullPolicy)

	local, _, _ := CreateExtraContainers(specs, PodOpts{LocalBuiltImages: true})
	assert.Equal(t, corev1.PullNever, local[0].ImagePullPolicy)
}

func TestAppendUniqueVolumes(t *testing.T) {
	existing := []corev1.Volume{{Name: "tmp"}, {Name: "shared"}}
	result := AppendUniqueVolumes(existing,
		corev1.Volume{Name: "tmp"},    // duplicate, skipped
		corev1.Volume{Name: "shared"}, // duplicate, skipped
		corev1.Volume{Name: "new"},    // appended
	)

	assert.Len(t, result, 3)
	names := []string{result[0].Name, result[1].Name, result[2].Name}
	assert.Equal(t, []string{"tmp", "shared", "new"}, names)
}

func TestCreatePodSpec_NilAndEmptyPodSettingsLeaveSchedulingUnset(t *testing.T) {
	for name, settings := range map[string]*podtypes.PodSettings{
		"nil":   nil,
		"empty": {},
	} {
		t.Run(name, func(t *testing.T) {
			spec := CreatePodSpec(nil, nil, "sa", "medium", new(corev1.RestartPolicyAlways), settings, "my-app")
			assert.Nil(t, spec.NodeSelector)
			assert.Nil(t, spec.Tolerations)
		})
	}
}

func TestCreatePodSpec_NodeSelectorAndTolerations(t *testing.T) {
	settings := &podtypes.PodSettings{
		TerminationGracePeriodSeconds: 30,
		NodeSelector: map[string]string{
			"kubernetes.io/arch": "amd64",
			"nodepool":           "compute",
		},
		Tolerations: []corev1.Toleration{
			{
				Key:      "dedicated",
				Operator: corev1.TolerationOpEqual,
				Value:    "gpu",
				Effect:   corev1.TaintEffectNoSchedule,
			},
			{
				Key:               "node.kubernetes.io/unreachable",
				Operator:          corev1.TolerationOpExists,
				Effect:            corev1.TaintEffectNoExecute,
				TolerationSeconds: new(int64(30)),
			},
		},
	}

	spec := CreatePodSpec(nil, nil, "sa", "medium", new(corev1.RestartPolicyAlways), settings, "my-app")

	assert.Equal(t, settings.NodeSelector, spec.NodeSelector)
	assert.Equal(t, settings.Tolerations, spec.Tolerations)

	// Mutating the generated PodSpec must not mutate the caller's PodSettings.
	spec.NodeSelector["mutated"] = "true"
	*spec.Tolerations[1].TolerationSeconds = 99

	assert.NotContains(t, settings.NodeSelector, "mutated")
	assert.Equal(t, int64(30), *settings.Tolerations[1].TolerationSeconds)
}
