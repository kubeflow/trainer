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

package e2e

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	apiruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/config"
	jobset "sigs.k8s.io/jobset/api/jobset/v1alpha2"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/constants"
	testingutil "github.com/kubeflow/trainer/v2/pkg/util/testing"
)

var _ = ginkgo.Describe("TrainJob network isolation", func() {
	ginkgo.It("isolates job and cache ingress without restricting egress and repairs active policies", func() {
		if os.Getenv("TRAINER_NETWORK_POLICY_E2E") != "true" {
			ginkgo.Skip("requires TrainJobNetworkPolicy enabled with testdata/network-policy-values.yaml")
		}
		var namespaces []*corev1.Namespace
		for range 2 {
			ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "network-policy-"}}
			gomega.Expect(k8sClient.Create(ctx, ns)).To(gomega.Succeed())
			namespaces = append(namespaces, ns)
			ginkgo.DeferCleanup(func() { gomega.Expect(k8sClient.Delete(ctx, ns)).To(gomega.Succeed()) })
			runtime := &trainer.TrainingRuntime{
				ObjectMeta: metav1.ObjectMeta{Name: "http", Namespace: ns.Name},
				Spec: trainer.TrainingRuntimeSpec{Template: trainer.JobSetTemplateSpec{Spec: jobset.JobSetSpec{
					ReplicatedJobs: []jobset.ReplicatedJob{{Name: "node", Template: batchv1.JobTemplateSpec{
						ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{constants.LabelTrainJobAncestor: constants.AncestorTrainer}},
						Spec:       batchv1.JobSpec{Template: corev1.PodTemplateSpec{Spec: networkTestPodSpec()}},
					}}},
				}}},
			}
			gomega.Expect(k8sClient.Create(ctx, runtime)).To(gomega.Succeed())
		}
		// A standalone LWS with the expected cache name must stay independent.
		foreignCachePods := networkTestCache(namespaces[0].Name, "gamma-cache", nil, false)
		foreignCache := &foreignCachePods[0]
		jobs := []*trainer.TrainJob{}
		for _, placement := range []struct{ namespace, name string }{
			{namespaces[0].Name, "alpha"}, {namespaces[0].Name, "beta"}, {namespaces[1].Name, "alpha"}, {namespaces[0].Name, "gamma"},
		} {
			job := testingutil.MakeTrainJobWrapper(placement.namespace, placement.name).
				RuntimeRef(trainer.GroupVersion.WithKind(trainer.TrainingRuntimeKind), "http").
				Trainer(&trainer.Trainer{NumNodes: ptr.To(int32(2))}).Obj()
			gomega.Expect(k8sClient.Create(ctx, job)).To(gomega.Succeed())
			jobs = append(jobs, job)
		}
		workers := make([][]corev1.Pod, len(jobs))
		for i, job := range jobs {
			gomega.Eventually(func(g gomega.Gomega) {
				pods := &corev1.PodList{}
				g.Expect(k8sClient.List(ctx, pods, client.InNamespace(job.Namespace), client.MatchingLabels{jobset.JobSetNameKey: job.Name})).To(gomega.Succeed())
				g.Expect(pods.Items).To(gomega.HaveLen(2))
				for _, pod := range pods.Items {
					g.Expect(pod.Status.Phase).To(gomega.Equal(corev1.PodRunning))
					g.Expect(pod.Status.PodIP).NotTo(gomega.BeEmpty())
				}
				workers[i] = pods.Items
			}, 3*time.Minute, time.Second).Should(gomega.Succeed())
		}
		// Legacy caches have no UID labels; the controller must verify and backfill both pods.
		cachePods := networkTestCache(jobs[0].Namespace, "alpha-cache", jobs[0], false)
		otherCachePods := networkTestCache(jobs[1].Namespace, "beta-cache", jobs[1], true)
		cache, cacheWorker := &cachePods[0], &cachePods[1]
		otherCache := &otherCachePods[0]
		outsider := networkTestPod(namespaces[0].Name, "outsider", nil)
		gomega.Expect(k8sClient.Create(ctx, outsider)).To(gomega.Succeed())
		gomega.Eventually(func(g gomega.Gomega) {
			g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(outsider), outsider)).To(gomega.Succeed())
			g.Expect(outsider.Status.Phase).To(gomega.Equal(corev1.PodRunning))
			g.Expect(outsider.Status.PodIP).NotTo(gomega.BeEmpty())
		}, time.Minute, time.Second).Should(gomega.Succeed())
		for i := range foreignCachePods {
			pod := &foreignCachePods[i]
			uid := pod.UID
			gomega.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(pod), pod)).To(gomega.Succeed())
			gomega.Expect(pod.UID).To(gomega.Equal(uid))
			gomega.Expect(pod.Labels).NotTo(gomega.HaveKey(constants.LabelTrainJobCacheUID))
		}
		a, b, c := workers[0], workers[1], workers[2]
		for _, pair := range [][2]*corev1.Pod{{&a[0], &a[1]}, {&b[0], &b[1]}, {&c[0], &c[1]}, {&a[0], cache}, {cache, &a[0]}, {&a[0], cacheWorker}, {cacheWorker, &a[0]}, {cache, cacheWorker}, {&b[0], otherCache}, {&a[0], outsider}, {cache, outsider}, {outsider, foreignCache}, {&workers[3][0], foreignCache}} {
			source, target := pair[0], pair[1]
			ginkgo.By(fmt.Sprintf("allow %s/%s -> %s/%s", source.Namespace, source.Name, target.Namespace, target.Name))
			gomega.Eventually(func() error { return networkTestRequest(source, target, true) }, 30*time.Second, time.Second).Should(gomega.Succeed())
		}
		ginkgo.By("allow DNS egress")
		output, err := networkTestExec(&a[0], "nslookup", "kubernetes.default.svc.cluster.local")
		gomega.Expect(err).NotTo(gomega.HaveOccurred(), output)
		for _, pair := range [][2]*corev1.Pod{{&a[0], &b[0]}, {&b[0], &a[0]}, {&a[0], &c[0]}, {&c[0], &a[0]}, {outsider, &a[0]}, {outsider, cache}, {&a[0], otherCache}, {otherCache, &a[0]}, {cache, otherCache}, {foreignCache, &workers[3][0]}} {
			source, target := pair[0], pair[1]
			ginkgo.By(fmt.Sprintf("deny %s/%s -> %s/%s", source.Namespace, source.Name, target.Namespace, target.Name))
			gomega.Eventually(func() error { return networkTestRequest(source, target, false) }, 30*time.Second, time.Second).Should(gomega.Succeed())
		}
		ginkgo.By("repair the identity of an existing cache Pod without restarting it")
		cacheUID := cache.UID
		before := cache.DeepCopy()
		delete(cache.Labels, constants.LabelTrainJobCacheUID)
		gomega.Expect(k8sClient.Patch(ctx, cache, client.MergeFrom(before))).To(gomega.Succeed())
		gomega.Eventually(func(g gomega.Gomega) {
			g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(cache), cache)).To(gomega.Succeed())
			g.Expect(cache.Labels[constants.LabelTrainJobCacheUID]).To(gomega.Equal(string(jobs[0].UID)))
			g.Expect(cache.UID).To(gomega.Equal(cacheUID))
		}, 30*time.Second, time.Second).Should(gomega.Succeed())
		ginkgo.By("backfill a replacement Pod from a legacy cache template")
		cacheWorkerUID := cacheWorker.UID
		cacheWorkerKey := client.ObjectKeyFromObject(cacheWorker)
		gomega.Expect(k8sClient.Delete(ctx, cacheWorker, client.GracePeriodSeconds(0))).To(gomega.Succeed())
		replacement := &corev1.Pod{}
		gomega.Eventually(func(g gomega.Gomega) {
			g.Expect(k8sClient.Get(ctx, cacheWorkerKey, replacement)).To(gomega.Succeed())
			g.Expect(replacement.UID).NotTo(gomega.Equal(cacheWorkerUID))
			g.Expect(replacement.Labels[constants.LabelTrainJobCacheUID]).To(gomega.Equal(string(jobs[0].UID)))
			g.Expect(replacement.Status.Phase).To(gomega.Equal(corev1.PodRunning))
			g.Expect(replacement.Status.PodIP).NotTo(gomega.BeEmpty())
		}, time.Minute, time.Second).Should(gomega.Succeed())
		gomega.Eventually(func() error { return networkTestRequest(&a[0], replacement, true) }, 30*time.Second, time.Second).Should(gomega.Succeed())
		gomega.Eventually(func() error { return networkTestRequest(outsider, replacement, false) }, 30*time.Second, time.Second).Should(gomega.Succeed())
		policy := &networkingv1.NetworkPolicy{}
		key := client.ObjectKey{Namespace: jobs[0].Namespace, Name: "trainjob-" + string(jobs[0].UID)}
		gomega.Expect(k8sClient.Get(ctx, key, policy)).To(gomega.Succeed())
		gomega.Expect(policy.Spec.PolicyTypes).To(gomega.Equal([]networkingv1.PolicyType{networkingv1.PolicyTypeIngress}))
		gomega.Expect(policy.Spec.Egress).To(gomega.BeEmpty())
		ginkgo.By("repair an ingress rule edit on an active policy")
		originalIngress := policy.DeepCopy().Spec.Ingress
		policy.Spec.Ingress = append(policy.Spec.Ingress, networkingv1.NetworkPolicyIngressRule{})
		gomega.Expect(k8sClient.Update(ctx, policy)).To(gomega.Succeed())
		gomega.Eventually(func(g gomega.Gomega) {
			g.Expect(k8sClient.Get(ctx, key, policy)).To(gomega.Succeed())
			g.Expect(policy.Spec.Ingress).To(gomega.Equal(originalIngress))
		}, 30*time.Second, time.Second).Should(gomega.Succeed())
		gomega.Eventually(func() error { return networkTestRequest(&b[0], &a[0], false) }, 30*time.Second, time.Second).Should(gomega.Succeed())
		ginkgo.By("recreate a deleted policy")
		oldUID := policy.UID
		gomega.Expect(k8sClient.Delete(ctx, policy)).To(gomega.Succeed())
		gomega.Eventually(func(g gomega.Gomega) {
			g.Expect(k8sClient.Get(ctx, key, policy)).To(gomega.Succeed())
			g.Expect(policy.UID).NotTo(gomega.Equal(oldUID))
		}, 30*time.Second, time.Second).Should(gomega.Succeed())
		gomega.Eventually(func() error { return networkTestRequest(&b[0], &a[0], false) }, 30*time.Second, time.Second).Should(gomega.Succeed())
		ginkgo.By("garbage collect policies when their TrainJob is deleted")
		gomega.Expect(k8sClient.Delete(ctx, jobs[0])).To(gomega.Succeed())
		for _, name := range []string{key.Name, "trainjob-cache-" + string(jobs[0].UID)} {
			gomega.Eventually(func() bool {
				return apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: name}, &networkingv1.NetworkPolicy{}))
			}, time.Minute, time.Second).Should(gomega.BeTrue())
		}
	})
})

func networkTestCache(namespace, name string, job *trainer.TrainJob, labeled bool) []corev1.Pod {
	ginkgo.GinkgoHelper()
	template := &corev1.PodTemplateSpec{Spec: networkTestPodSpec()}
	template.Spec.RestartPolicy = corev1.RestartPolicyAlways
	if labeled {
		template.Labels = map[string]string{constants.LabelTrainJobCacheUID: string(job.UID)}
	}
	podTemplate, err := apiruntime.DefaultUnstructuredConverter.ToUnstructured(template)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	lws := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "leaderworkerset.x-k8s.io/v1", "kind": "LeaderWorkerSet",
		"spec": map[string]any{
			"replicas": int64(1),
			"leaderWorkerTemplate": map[string]any{
				"size": int64(2), "leaderTemplate": podTemplate, "workerTemplate": podTemplate,
			},
		},
	}}
	lws.SetName(name)
	lws.SetNamespace(namespace)
	if job != nil {
		lws.SetOwnerReferences([]metav1.OwnerReference{*metav1.NewControllerRef(job, trainer.GroupVersion.WithKind(trainer.TrainJobKind))})
	}
	gomega.Expect(k8sClient.Create(ctx, lws)).To(gomega.Succeed())
	pods := &corev1.PodList{}
	gomega.Eventually(func(g gomega.Gomega) {
		g.Expect(k8sClient.List(ctx, pods, client.InNamespace(namespace), client.MatchingLabels{"leaderworkerset.sigs.k8s.io/name": name})).To(gomega.Succeed())
		g.Expect(pods.Items).To(gomega.HaveLen(2))
		for _, pod := range pods.Items {
			g.Expect(pod.Status.Phase).To(gomega.Equal(corev1.PodRunning))
			g.Expect(pod.Status.PodIP).NotTo(gomega.BeEmpty())
			if job != nil {
				g.Expect(pod.Labels[constants.LabelTrainJobCacheUID]).To(gomega.Equal(string(job.UID)))
			} else {
				g.Expect(pod.Labels).NotTo(gomega.HaveKey(constants.LabelTrainJobCacheUID))
			}
		}
	}, 3*time.Minute, time.Second).Should(gomega.Succeed())
	return pods.Items
}

func networkTestPodSpec() corev1.PodSpec {
	return corev1.PodSpec{RestartPolicy: corev1.RestartPolicyNever, Containers: []corev1.Container{{
		Name: "node", Image: "busybox:1.37.0", Command: []string{"sh", "-c", "mkdir -p /www; echo ok >/www/index.html; exec httpd -f -p 8080 -h /www"},
	}}}
}

func networkTestPod(namespace, name string, labels map[string]string) *corev1.Pod {
	return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name, Labels: labels}, Spec: networkTestPodSpec()}
}

func networkTestRequest(source, target *corev1.Pod, allowed bool) error {
	output, err := networkTestExec(source, "wget", "-T", "2", "-qO-", "http://"+net.JoinHostPort(target.Status.PodIP, "8080"))
	if allowed {
		if err != nil {
			return fmt.Errorf("request failed: %w: %s", err, output)
		}
		if strings.TrimSpace(output) != "ok" {
			return fmt.Errorf("unexpected HTTP body: %s", output)
		}
	} else if err == nil || !strings.Contains(output, "timed out") {
		return fmt.Errorf("expected network timeout, got %v: %s", err, output)
	}
	return nil
}

func networkTestExec(pod *corev1.Pod, command ...string) (string, error) {
	cfg := config.GetConfigOrDie()
	clientset, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return "", err
	}
	req := clientset.CoreV1().RESTClient().Post().Resource("pods").Name(pod.Name).Namespace(pod.Namespace).SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{Command: command, Container: "node", Stdout: true, Stderr: true}, scheme.ParameterCodec)
	executor, err := remotecommand.NewSPDYExecutor(cfg, "POST", req.URL())
	if err != nil {
		return "", err
	}
	var output, stderr bytes.Buffer
	execCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	err = executor.StreamWithContext(execCtx, remotecommand.StreamOptions{Stdout: &output, Stderr: &stderr})
	return output.String() + stderr.String(), err
}
