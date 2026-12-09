package dynamic

import (
	"github.com/kartverket/skiperator/v2/pkg/reconciliation"
	"github.com/kartverket/skiperator/v2/pkg/resourcegenerator/resourceutils/generator"
)

const (
	AlloyAgentName      = "alloy"
	AlloyAgentNamespace = "grafana-alloy"

	// k8s-monitoring Helm chart Alloy, which is replacing the grafana-alloy agent
	AlloyMetricsName      = "alloy-metrics"
	AlloyMetricsInstance  = "k8s-monitoring-alloy-metrics"
	AlloyMetricsNamespace = "monitoring"
)

var multiGenerator = generator.NewMulti()

func Generate(r reconciliation.Reconciliation) error {
	return multiGenerator.Generate(r, "NetworkPolicy")
}
