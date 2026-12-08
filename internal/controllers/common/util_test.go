package common

import (
	"testing"
	"time"

	commontypes "github.com/kartverket/skiperator/v2/api/common"
	istiov1alpha1 "github.com/kartverket/skiperator/v2/api/common/istiotypes"
	"github.com/kartverket/skiperator/v2/api/common/podtypes"
	"github.com/kartverket/skiperator/v2/api/v1alpha1"
	"github.com/kartverket/skiperator/v2/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"k8s.io/apimachinery/pkg/api/meta"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestShouldReconcile(t *testing.T) {
	r := testutil.GetTestMinimalAppReconciliation()
	app := r.GetSKIPObject().(*v1alpha1.Application)
	assert.True(t, ShouldReconcile(app))
	app.Labels["skiperator.kartverket.no/ignore"] = "true"
	assert.False(t, ShouldReconcile(app))
}

func TestStatusDiffWithTimestamp(t *testing.T) {
	status := &v1alpha1.SkiperatorStatus{
		Summary: v1alpha1.Status{
			Status:    v1alpha1.SYNCED,
			Message:   "All subresources synced",
			TimeStamp: time.Now().String(),
		},
		Conditions: []v1.Condition{
			{
				ObservedGeneration: 1,
				LastTransitionTime: v1.Now(),
			},
		},
		SubResources: map[string]v1alpha1.Status{
			"test": {
				Status:    v1alpha1.SYNCED,
				Message:   "All subresources synced",
				TimeStamp: time.Now().String(),
			},
		},
	}
	tmpStatus := status.DeepCopy()
	status.Summary.TimeStamp = time.Now().String()
	status.Conditions[0].LastTransitionTime = v1.Now()
	status.SubResources["test"] = v1alpha1.Status{
		Status:    v1alpha1.SYNCED,
		Message:   "All subresources synced",
		TimeStamp: time.Now().String(),
	}

	//assert that timestamps are in fact different
	assert.NotEqual(t, tmpStatus.Summary.TimeStamp, status.Summary.TimeStamp)
	assert.NotEqual(t, tmpStatus.Conditions[0].LastTransitionTime, status.Conditions[0].LastTransitionTime)
	assert.NotEqual(t, tmpStatus.SubResources["test"].TimeStamp, status.SubResources["test"].TimeStamp)

	//assert zero diff
	diff, err := GetObjectDiff(tmpStatus, status)
	assert.NoError(t, err)
	assert.Equal(t, 0, len(diff))
}

func TestClearGatewayAPIConditions(t *testing.T) {
	now := v1.Now()
	app := &v1alpha1.Application{}
	app.GetStatus().MigrationStartedAt = &now
	app.GetStatus().SetReadyCondition(v1.ConditionTrue, 1, "Reconciled", "ready")
	app.GetStatus().SetStandardRoutingReadyCondition(v1.ConditionFalse, 1, "MigrationStalled", "stalled")
	app.GetStatus().SetLegacyRoutingActiveCondition(v1.ConditionTrue, 1, "LegacyRoutingActive", "active")
	app.GetStatus().SetSharedRoutingResourcesCondition(v1.ConditionTrue, 1, "SharedRoutingResourcesActive", "shared")

	ClearGatewayAPIConditions(app)

	assert.Nil(t, app.GetStatus().MigrationStartedAt)
	assert.NotNil(t, meta.FindStatusCondition(app.Status.Conditions, commontypes.ReadyConditionType))
	assert.Nil(t, meta.FindStatusCondition(app.Status.Conditions, commontypes.StandardRoutingReadyConditionType))
	assert.Nil(t, meta.FindStatusCondition(app.Status.Conditions, commontypes.LegacyRoutingActiveConditionType))
	assert.Nil(t, meta.FindStatusCondition(app.Status.Conditions, commontypes.SharedRoutingResourcesType))
}

func TestShouldNormalizeHosts(t *testing.T) {
	// Empty cases
	t.Run("empty_cases", func(t *testing.T) {
		assert.True(t, IsExternalRulesValid(nil))
		assert.True(t, IsExternalRulesValid(&podtypes.AccessPolicy{}))
	})

	// Valid cases
	t.Run("single_domain", func(t *testing.T) {
		singleDomain := externalPolicyTo(
			podtypes.ExternalRule{
				Host: "foo.com",
				Ports: []podtypes.ExternalPort{
					{Port: 80, Name: "http"},
					{Port: 443, Name: "https"},
				},
			},
		)
		assert.True(t, IsExternalRulesValid(singleDomain))
	})

	t.Run("cloudsql_host", func(t *testing.T) {
		cloudsqlHost := externalPolicyTo(
			podtypes.ExternalRule{
				Host: "backstage-pg-01-something",
				Ip:   "10.144.0.123",
				Ports: []podtypes.ExternalPort{
					{Port: 5432, Name: "sql", Protocol: "tcp"},
				},
			},
		)
		assert.True(t, IsExternalRulesValid(cloudsqlHost))
	})

	t.Run("cloudsql_ip", func(t *testing.T) {
		cloudsqlHost := externalPolicyTo(
			podtypes.ExternalRule{
				Host: "10.144.0.123",
				Ip:   "10.144.0.123",
				Ports: []podtypes.ExternalPort{
					{Port: 5432, Name: "sql", Protocol: "tcp"},
				},
			},
		)
		assert.True(t, IsExternalRulesValid(cloudsqlHost))
	})

	t.Run("wildcard_domain", func(t *testing.T) {
		wildcardDomain := externalPolicyTo(
			podtypes.ExternalRule{
				Host: "*.foo.com",
				Ports: []podtypes.ExternalPort{
					{Port: 443, Name: "https", Protocol: "HTTPS"},
				},
			},
		)
		assert.True(t, IsExternalRulesValid(wildcardDomain))
	})

	// Invalid cases
	t.Run("duplicate_domain", func(t *testing.T) {
		duplicateDomain := externalPolicyTo(
			podtypes.ExternalRule{
				Host: "foo.com",
				Ports: []podtypes.ExternalPort{
					{Port: 80, Name: "http"},
				},
			},
			podtypes.ExternalRule{
				Host: "foo.com",
				Ports: []podtypes.ExternalPort{
					{Port: 443, Name: "https"},
				},
			},
		)
		assert.False(t, IsExternalRulesValid(duplicateDomain))
	})

	t.Run("duplicate_domain_with_casing", func(t *testing.T) {
		duplicateDomainWithCasing := externalPolicyTo(
			podtypes.ExternalRule{
				Host: "FoO.CoM",
				Ports: []podtypes.ExternalPort{
					{Port: 80, Name: "http"},
				},
			},
			podtypes.ExternalRule{
				Host: "foo.com",
				Ports: []podtypes.ExternalPort{
					{Port: 443, Name: "https"},
				},
			},
		)
		assert.False(t, IsExternalRulesValid(duplicateDomainWithCasing))
	})

	t.Run("bad_hostname", func(t *testing.T) {
		badHostname := externalPolicyTo(
			podtypes.ExternalRule{
				Host: "foo.999",
				Ports: []podtypes.ExternalPort{
					{Port: 80, Name: "http"},
				},
			},
		)
		assert.False(t, IsExternalRulesValid(badHostname))
	})

	t.Run("bad_wildcard_hostname", func(t *testing.T) {
		badWildcardHostname := externalPolicyTo(
			podtypes.ExternalRule{
				Host: "*foo.com",
				Ports: []podtypes.ExternalPort{
					{Port: 443, Name: "https", Protocol: "HTTPS"},
				},
			},
		)
		assert.False(t, IsExternalRulesValid(badWildcardHostname))
	})

	t.Run("protocol_in_host", func(t *testing.T) {
		protocolInHost := externalPolicyTo(
			podtypes.ExternalRule{
				Host: "http://foo.com",
				Ports: []podtypes.ExternalPort{
					{Port: 80, Name: "http"},
				},
			},
		)
		assert.False(t, IsExternalRulesValid(protocolInHost))
	})
}

func externalPolicyTo(rules ...podtypes.ExternalRule) *podtypes.AccessPolicy {
	return &podtypes.AccessPolicy{
		Outbound: &podtypes.OutboundPolicy{
			External: rules,
		},
	}
}

func TestValidateContainerImageString(t *testing.T) {
	// IstioSettings to avoid nil pointer dereference in validation
	var dummyIstioSettings = &istiov1alpha1.IstioSettingsApplication{
		IstioSettingsBase: istiov1alpha1.IstioSettingsBase{},
	}
	t.Run("valid_image", func(t *testing.T) {
		assert.NoError(t, ValidateContainerImageString(&v1alpha1.Application{
			Spec: v1alpha1.ApplicationSpec{
				Image:         "valid-image/string:latest",
				IstioSettings: dummyIstioSettings,
			},
		}))
	})

	t.Run("image_without_tag", func(t *testing.T) {
		assert.NoError(t, ValidateContainerImageString(&v1alpha1.Application{
			Spec: v1alpha1.ApplicationSpec{
				Image:         "myrepo/myimage",
				IstioSettings: dummyIstioSettings,
			},
		}))
	})

	// Invalid cases
	t.Run("invalid_image", func(t *testing.T) {
		assert.Error(t, ValidateContainerImageString(&v1alpha1.Application{
			Spec: v1alpha1.ApplicationSpec{
				Image:         "invalid image_string *4'20",
				IstioSettings: dummyIstioSettings,
			},
		}))
	})

	t.Run("empty_image", func(t *testing.T) {
		assert.Error(t, ValidateContainerImageString(&v1alpha1.Application{
			Spec: v1alpha1.ApplicationSpec{
				Image:         "",
				IstioSettings: dummyIstioSettings,
			},
		}))
	})
}

func outboundPolicyTo(applications ...string) *podtypes.AccessPolicy {
	rules := make([]podtypes.InternalRule, len(applications))
	for i, application := range applications {
		rules[i] = podtypes.InternalRule{Application: application}
	}
	return &podtypes.AccessPolicy{
		Outbound: &podtypes.OutboundPolicy{
			Rules: rules,
		},
	}
}

func TestOutboundTargets(t *testing.T) {
	tests := map[string]struct {
		accessPolicy *podtypes.AccessPolicy
		expected     []string
	}{
		"no access policy":  {accessPolicy: nil, expected: nil},
		"no outbound rules": {accessPolicy: externalPolicyTo(podtypes.ExternalRule{Host: "example.com"}), expected: []string{}},
		"one target":        {accessPolicy: outboundPolicyTo("second"), expected: []string{"second"}},
		"several targets":   {accessPolicy: outboundPolicyTo("second", "third"), expected: []string{"second", "third"}},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, test.expected, OutboundTargets(test.accessPolicy))
		})
	}
}
