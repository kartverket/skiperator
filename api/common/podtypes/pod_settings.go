package podtypes

import corev1 "k8s.io/api/core/v1"

// PodSettings
//
// +kubebuilder:object:generate=true
type PodSettings struct {
	// Annotations that are set on Pods created by Skiperator. These annotations can for example be used to change the behaviour of sidecars and similar.
	//
	//+kubebuilder:validation:Optional
	Annotations map[string]string `json:"annotations,omitempty"`

	// TerminationGracePeriodSeconds determines how long Kubernetes waits after a SIGTERM signal sent to a Pod before terminating the pod. If your application uses longer than
	// 30 seconds to terminate, you should increase TerminationGracePeriodSeconds.
	//
	//+kubebuilder:validation:Optional
	//+kubebuilder:default:=30
	TerminationGracePeriodSeconds int64 `json:"terminationGracePeriodSeconds,omitempty"`

	// DisablePodSpreadTopologyConstraints specifies whether to disable the addition of Pod Topology Spread Constraints to
	// a given pod.
	//
	//+kubebuilder:validation:Optional
	//+kubebuilder:default:=false
	DisablePodSpreadTopologyConstraints bool `json:"disablePodSpreadTopologyConstraints,omitempty"`

	// NodeSelector is a selector which must be true for the pod to fit on a node.
	// Selector which must match a node's labels for the pod to be scheduled on that node.
	//
	//+kubebuilder:validation:Optional
	NodeSelector map[string]string `json:"nodeSelector,omitempty"`

	// Tolerations allow the scheduler to schedule pods onto nodes with matching taints.
	//
	//+kubebuilder:validation:Optional
	Tolerations []corev1.Toleration `json:"tolerations,omitempty"`
}
