/*
Copyright The Kubeflow Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package e2eupgrade

import (
	"testing"
	"time"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	jobsetv1alpha2 "sigs.k8s.io/jobset/api/jobset/v1alpha2"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	testingutil "github.com/kubeflow/trainer/v2/pkg/util/testing"
	"github.com/kubeflow/trainer/v2/test/util"
)

// Both phases must agree on these names, since they run in separate processes.
const namespace = "upgrade-e2e"

// resumeTimeout bounds how long the upgraded controller may take to unsuspend
// the JobSet. When the update is rejected (e.g. an immutable field), the JobSet
// stays suspended forever, so there is no point waiting the full TimeoutE2E.
const resumeTimeout = 3 * time.Minute

// Each TrainJob is created suspended on the last release and resumed after the
// upgrade. They cover the two ways v2.4.0 broke this (#4441): a plugin adding
// env vars to the MPI launcher, and env injected when spec.trainer is omitted.
func suspendedTrainJobs() []*trainer.TrainJob {
	return []*trainer.TrainJob{
		testingutil.MakeTrainJobWrapper(namespace, "torch-no-trainer").
			RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "torch-distributed").
			Suspend(true).
			Obj(),
		testingutil.MakeTrainJobWrapper(namespace, "deepspeed").
			RuntimeRef(trainer.SchemeGroupVersion.WithKind(trainer.ClusterTrainingRuntimeKind), "deepspeed-distributed").
			Trainer(&trainer.Trainer{
				NumNodes: ptr.To(int32(2)),
				// Keep the launcher command small so the test isolates JobSet resume.
				Command: []string{"echo", "resumed"},
			}).
			Suspend(true).
			Obj(),
	}
}

func TestSuspendedTrainJobs(t *testing.T) {
	want := map[string]struct {
		runtime string
		trainer *trainer.Trainer
	}{
		"torch-no-trainer": {runtime: "torch-distributed"},
		"deepspeed": {
			runtime: "deepspeed-distributed",
			trainer: &trainer.Trainer{NumNodes: ptr.To(int32(2)), Command: []string{"echo", "resumed"}},
		},
	}
	g := gomega.NewWithT(t)
	for _, job := range suspendedTrainJobs() {
		g.Expect(want).To(gomega.HaveKey(job.Name))
		g.Expect(job.Spec.Suspend).To(gomega.Equal(ptr.To(true)))
		g.Expect(job.Spec.RuntimeRef.Name).To(gomega.Equal(want[job.Name].runtime))
		g.Expect(job.Spec.Trainer).To(gomega.Equal(want[job.Name].trainer))
		delete(want, job.Name)
	}
	g.Expect(want).To(gomega.BeEmpty())
}

var _ = ginkgo.Describe("TrainJob upgrade", func() {
	ginkgo.It("creates suspended TrainJobs on the previous release", ginkgo.Label("pre-upgrade"), func() {
		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}}
		gomega.Expect(k8sClient.Create(ctx, ns)).To(gomega.Succeed())

		for _, trainJob := range suspendedTrainJobs() {
			ginkgo.By("Create suspended TrainJob " + trainJob.Name)
			gomega.Expect(k8sClient.Create(ctx, trainJob)).To(gomega.Succeed())

			ginkgo.By("Wait for the suspended JobSet of " + trainJob.Name)
			gomega.Eventually(func(g gomega.Gomega) {
				jobSet := &jobsetv1alpha2.JobSet{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), jobSet)).To(gomega.Succeed())
				g.Expect(jobSet.Spec.Suspend).To(gomega.Equal(ptr.To(true)))
			}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
		}
	})

	ginkgo.It("resumes the TrainJobs after the upgrade and runs them to completion", ginkgo.Label("post-upgrade"), func() {
		trainJobs := suspendedTrainJobs()
		for _, trainJob := range trainJobs {
			ginkgo.By("Resume TrainJob " + trainJob.Name)
			gotTrainJob := &trainer.TrainJob{}
			gomega.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).To(gomega.Succeed())
			patch := client.MergeFrom(gotTrainJob.DeepCopy())
			gotTrainJob.Spec.Suspend = ptr.To(false)
			gomega.Expect(k8sClient.Patch(ctx, gotTrainJob, patch)).To(gomega.Succeed())
		}

		for _, trainJob := range trainJobs {
			ginkgo.By("Wait for the JobSet of " + trainJob.Name + " to be resumed")
			gomega.Eventually(func(g gomega.Gomega) {
				jobSet := &jobsetv1alpha2.JobSet{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), jobSet)).To(gomega.Succeed())
				g.Expect(jobSet.Spec.Suspend).To(gomega.Equal(ptr.To(false)))
			}, resumeTimeout, util.Interval).Should(gomega.Succeed())
		}

		for _, trainJob := range trainJobs {
			ginkgo.By("Wait for TrainJob " + trainJob.Name + " to complete")
			gomega.Eventually(func(g gomega.Gomega) {
				gotTrainJob := &trainer.TrainJob{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(trainJob), gotTrainJob)).To(gomega.Succeed())
				g.Expect(meta.IsStatusConditionTrue(gotTrainJob.Status.Conditions, trainer.TrainJobComplete)).To(gomega.BeTrue())
			}, util.TimeoutE2E, util.Interval).Should(gomega.Succeed())
		}
	})
})
