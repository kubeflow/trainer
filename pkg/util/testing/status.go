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

package testing

import (
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apiruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	jobsetv1alpha2 "sigs.k8s.io/jobset/api/jobset/v1alpha2"

	configapi "github.com/kubeflow/trainer/v2/pkg/apis/config/v1alpha1"
	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/constants"
	"github.com/kubeflow/trainer/v2/pkg/util/cert"
)

const (
	statusTokenMountPath     = "/var/run/secrets/kubeflow/trainer"
	statusTokenVolumeName    = "kubeflow-trainer-token"
	statusTokenExpirySeconds = int64(3600)
	statusCACertKey          = "ca.crt"
	statusTokenFileName      = "token"
)

func statusPath(namespace, name string) string {
	return fmt.Sprintf("/apis/%s/%s/namespaces/%s/trainjobs/%s/status",
		trainer.GroupVersion.Group, trainer.GroupVersion.Version, namespace, name)
}

func statusTokenAudience(namespace, name string) string {
	return fmt.Sprintf("%s/%s/namespaces/%s/trainjobs/%s/status",
		trainer.GroupVersion.Group, trainer.GroupVersion.Version, namespace, name)
}

// DefaultTestConfiguration returns a Configuration populated with controller defaults.
func DefaultTestConfiguration() *configapi.Configuration {
	cfg := &configapi.Configuration{}
	configapi.SetDefaults_Configuration(cfg)
	return cfg
}

// MakeWebhookCertSecret returns the operator TLS secret expected by the TrainJobStatus plugin.
func MakeWebhookCertSecret(caCert string) *corev1.Secret {
	return MakeSecretWrapper("kubeflow-trainer-webhook-cert", cert.GetOperatorNamespace()).
		WithData(map[string][]byte{statusCACertKey: []byte(caCert)}).
		Obj()
}

// MakeTrainJobStatusConfigMap returns the TLS ConfigMap created by the TrainJobStatus plugin.
func MakeTrainJobStatusConfigMap(namespace, trainJobName, uid, caCert string) *corev1.ConfigMap {
	return MakeConfigMapWrapper(fmt.Sprintf("%s-tls-config", trainJobName), namespace).
		WithLabels(map[string]string{constants.LabelTrainJobName: trainJobName}).
		ControllerReference(trainer.SchemeGroupVersion.WithKind(trainer.TrainJobKind), trainJobName, uid).
		WithData(map[string]string{statusCACertKey: caCert}).
		Obj()
}

// TrainJobStatus injects the TrainJobStatus env vars, volume mount, and projected volume onto rJobName.
func (j *JobSetWrapper) TrainJobStatus(rJobName, trainJobNamespace, trainJobName string) *JobSetWrapper {
	AddTrainJobStatusToJobSet(&j.JobSet, rJobName, trainJobNamespace, trainJobName)
	return j
}

// AddTrainJobStatusToJobSet appends the TrainJobStatus env vars, volume mount, and projected
// volume to rJobName in jobSet using default configuration settings.
func AddTrainJobStatusToJobSet(jobSet *jobsetv1alpha2.JobSet, rJobName, trainJobNamespace, trainJobName string) {
	if jobSet == nil {
		return
	}
	cfg := DefaultTestConfiguration()
	statusURL := fmt.Sprintf(
		"https://%s.%s.svc:%d%s",
		cfg.CertManagement.ServiceName,
		cert.GetOperatorNamespace(),
		*cfg.StatusServer.Port,
		statusPath(trainJobNamespace, trainJobName),
	)
	envVars := []corev1.EnvVar{
		{Name: "KUBEFLOW_TRAINER_SERVER_URL", Value: statusURL},
		{Name: "KUBEFLOW_TRAINER_SERVER_CA_CERT", Value: fmt.Sprintf("%s/%s", statusTokenMountPath, statusCACertKey)},
		{Name: "KUBEFLOW_TRAINER_SERVER_TOKEN", Value: fmt.Sprintf("%s/%s", statusTokenMountPath, statusTokenFileName)},
	}
	volMount := corev1.VolumeMount{
		Name:      statusTokenVolumeName,
		MountPath: statusTokenMountPath,
		ReadOnly:  true,
	}
	volume := corev1.Volume{
		Name: statusTokenVolumeName,
		VolumeSource: corev1.VolumeSource{
			Projected: &corev1.ProjectedVolumeSource{
				Sources: []corev1.VolumeProjection{
					{
						ServiceAccountToken: &corev1.ServiceAccountTokenProjection{
							Audience:          statusTokenAudience(trainJobNamespace, trainJobName),
							ExpirationSeconds: ptr.To(statusTokenExpirySeconds),
							Path:              statusTokenFileName,
						},
					},
					{
						ConfigMap: &corev1.ConfigMapProjection{
							LocalObjectReference: corev1.LocalObjectReference{
								Name: fmt.Sprintf("%s-tls-config", trainJobName),
							},
							Items: []corev1.KeyToPath{{
								Key:  statusCACertKey,
								Path: statusCACertKey,
							}},
						},
					},
				},
			},
		},
	}

	for i := range jobSet.Spec.ReplicatedJobs {
		if jobSet.Spec.ReplicatedJobs[i].Name != rJobName {
			continue
		}
		podSpec := &jobSet.Spec.ReplicatedJobs[i].Template.Spec.Template.Spec
		for k := range podSpec.Containers {
			podSpec.Containers[k].Env = append(podSpec.Containers[k].Env, envVars...)
			podSpec.Containers[k].VolumeMounts = append(podSpec.Containers[k].VolumeMounts, volMount)
		}
		podSpec.Volumes = append(podSpec.Volumes, volume)
	}
}

// WithExpectedTrainJobStatus updates the JobSet in objs and appends the TLS ConfigMap
// built by the TrainJobStatus plugin.
func WithExpectedTrainJobStatus(
	objs []apiruntime.Object,
	trainJob *trainer.TrainJob,
	rJobName, caCert string,
) []apiruntime.Object {
	if len(objs) == 0 || trainJob == nil {
		return objs
	}
	out := make([]apiruntime.Object, 0, len(objs)+1)
	for _, obj := range objs {
		if js, ok := obj.(*jobsetv1alpha2.JobSet); ok {
			js = js.DeepCopy()
			AddTrainJobStatusToJobSet(js, rJobName, trainJob.Namespace, trainJob.Name)
			obj = js
		}
		out = append(out, obj)
	}
	out = append(out, MakeTrainJobStatusConfigMap(trainJob.Namespace, trainJob.Name, string(trainJob.UID), caCert))
	return out
}

// CompareObjectsByGVKAndName orders runtime objects deterministically by GVK, then Name.
func CompareObjectsByGVKAndName(a, b apiruntime.Object) bool {
	gvkA := a.GetObjectKind().GroupVersionKind().String()
	gvkB := b.GetObjectKind().GroupVersionKind().String()
	if gvkA != gvkB {
		return gvkA < gvkB
	}
	objA, okA := a.(client.Object)
	objB, okB := b.(client.Object)
	if okA && okB {
		return objA.GetName() < objB.GetName()
	}
	return false
}
