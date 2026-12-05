/*
Copyright 2025 The Kubeflow Authors.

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
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	"k8s.io/utils/ptr"
)

// EnvValue returns the literal value of the named env var, or "" when it is absent or uses a valueFrom source.
func EnvValue(envs []corev1ac.EnvVarApplyConfiguration, name string) string {
	for _, env := range envs {
		if ptr.Deref(env.Name, "") == name {
			return ptr.Deref(env.Value, "")
		}
	}
	return ""
}

// ContainerPorts returns the containerPort values declared on a container, in declaration order.
func ContainerPorts(ports []corev1ac.ContainerPortApplyConfiguration) []int32 {
	result := make([]int32, 0, len(ports))
	for _, port := range ports {
		result = append(result, ptr.Deref(port.ContainerPort, 0))
	}
	return result
}
