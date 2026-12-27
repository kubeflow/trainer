package coscheduling

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	apiruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	schedulerpluginsv1alpha1 "sigs.k8s.io/scheduler-plugins/apis/scheduling/v1alpha1"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/runtime"
)

func TestBuildDoesNotMutateRequests(t *testing.T) {
	scheme := apiruntime.NewScheme()
	if err := schedulerpluginsv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	quantity := resource.MustParse("2")
	quantity.ToDec() // The decimal form is shared between shallow copies.
	info := &runtime.Info{
		RuntimePolicy: runtime.RuntimePolicy{PodGroupPolicy: &trainer.PodGroupPolicy{
			Coscheduling: &trainer.CoschedulingPodGroupPolicySource{ScheduleTimeoutSeconds: ptr.To[int32](60)},
		}},
		TemplateSpec: runtime.TemplateSpec{PodSets: runtime.PodSets{{
			Count:             ptr.To[int32](3),
			SinglePodRequests: corev1.ResourceList{corev1.ResourceCPU: quantity},
		}}},
	}
	plugin := &CoScheduling{client: fake.NewClientBuilder().WithScheme(scheme).Build(), scheme: scheme}
	trainJob := &trainer.TrainJob{ObjectMeta: metav1.ObjectMeta{Name: "job", Namespace: "ns", UID: "uid"}}

	for range 2 {
		if _, err := plugin.Build(context.Background(), info, trainJob); err != nil {
			t.Fatal(err)
		}
	}
	got := info.TemplateSpec.PodSets[0].SinglePodRequests[corev1.ResourceCPU]
	if got.Cmp(resource.MustParse("2")) != 0 {
		t.Errorf("per-pod request = %s after Build, want 2", got.AsDec())
	}
}
