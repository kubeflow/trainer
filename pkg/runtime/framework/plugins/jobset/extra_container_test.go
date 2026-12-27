package jobset

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	apiruntime "k8s.io/apimachinery/pkg/runtime"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	jobsetv1alpha2 "sigs.k8s.io/jobset/api/jobset/v1alpha2"
	jobsetv1alpha2ac "sigs.k8s.io/jobset/client-go/applyconfiguration/jobset/v1alpha2"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/runtime"
	batchv1ac "k8s.io/client-go/applyconfigurations/batch/v1"
)

func TestBuildAppendsContainerAddedToPodSet(t *testing.T) {
	scheme := apiruntime.NewScheme()
	for _, add := range []func(*apiruntime.Scheme) error{jobsetv1alpha2.AddToScheme, trainer.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	spec := jobsetv1alpha2ac.JobSetSpec().WithReplicatedJobs(
		jobsetv1alpha2ac.ReplicatedJob().WithName("node").WithTemplate(
			batchv1ac.JobTemplateSpec().WithSpec(batchv1ac.JobSpec().WithTemplate(
				corev1ac.PodTemplateSpec().WithSpec(corev1ac.PodSpec().WithContainers(
					corev1ac.Container().WithName("trainer"),
				)),
			)),
		),
	)
	info := &runtime.Info{Scheduler: &runtime.Scheduler{}, TemplateSpec: runtime.TemplateSpec{
		ObjApply: spec,
		PodSets: runtime.PodSets{{
			Name:  "node",
			Count: ptr.To[int32](1),
			Containers: []runtime.Container{
				{Name: "trainer"},
				{Name: "sidecar", Image: "sidecar:1"},
			},
		}},
	}}
	plugin := &JobSet{client: fake.NewClientBuilder().WithScheme(scheme).Build(), scheme: scheme}
	trainJob := &trainer.TrainJob{ObjectMeta: metav1.ObjectMeta{Name: "job", Namespace: "ns", UID: "uid"}}

	if _, err := plugin.Build(context.Background(), info, trainJob); err != nil {
		t.Fatal(err)
	}
	containers := spec.ReplicatedJobs[0].Template.Spec.Template.Spec.Containers
	if len(containers) != 2 || *containers[1].Name != "sidecar" || *containers[1].Image != "sidecar:1" {
		t.Fatalf("containers = %d, want the sidecar appended", len(containers))
	}
}
