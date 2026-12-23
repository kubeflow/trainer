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

package config

import (
	"fmt"

	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/utils/ptr"

	configapi "github.com/kubeflow/trainer/v2/pkg/apis/config/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/util/tlsconfig"
)

// validate validates the configuration.
func validate(cfg *configapi.Configuration) field.ErrorList {
	var allErrs field.ErrorList

	// Validate webhook port
	if cfg.Webhook.Port != nil && (*cfg.Webhook.Port < 1 || *cfg.Webhook.Port > 65535) {
		allErrs = append(allErrs, field.Invalid(field.NewPath("webhook", "port"), *cfg.Webhook.Port, "must be between 1 and 65535"))
	}

	// Validate client connection QPS and Burst
	if cfg.ClientConnection != nil {
		if cfg.ClientConnection.QPS != nil && *cfg.ClientConnection.QPS < 0 {
			allErrs = append(allErrs, field.Invalid(field.NewPath("clientConnection", "qps"), *cfg.ClientConnection.QPS, "must be greater than or equal to 0"))
		}
		if cfg.ClientConnection.Burst != nil && *cfg.ClientConnection.Burst < 0 {
			allErrs = append(allErrs, field.Invalid(field.NewPath("clientConnection", "burst"), *cfg.ClientConnection.Burst, "must be greater than or equal to 0"))
		}
	}

	// Validate GroupKindConcurrency values
	if cfg.Controller != nil && cfg.Controller.GroupKindConcurrency != nil {
		for gk, concurrency := range cfg.Controller.GroupKindConcurrency {
			if concurrency < 1 {
				allErrs = append(allErrs, field.Invalid(field.NewPath("controller", "groupKindConcurrency").Key(gk), concurrency, "must be greater than 0"))
			}
		}
	}

	// Validate status server config
	if cfg.StatusServer != nil {
		if cfg.StatusServer.Port != nil && (*cfg.StatusServer.Port < 1 || *cfg.StatusServer.Port > 65535) {
			allErrs = append(allErrs, field.Invalid(field.NewPath("statusServer", "port"), *cfg.StatusServer.Port, "must be between 1 and 65535"))
		}
		if cfg.StatusServer.QPS != nil && *cfg.StatusServer.QPS < 0 {
			allErrs = append(allErrs, field.Invalid(field.NewPath("statusServer", "qps"), *cfg.StatusServer.QPS, "must be greater than or equal to 0"))
		}
		if cfg.StatusServer.Burst != nil && *cfg.StatusServer.Burst < 0 {
			allErrs = append(allErrs, field.Invalid(field.NewPath("statusServer", "burst"), *cfg.StatusServer.Burst, "must be greater than or equal to 0"))
		}
	}

	// Validate search algorithm resources: the API server would reject the search algorithm
	// Deployment of every OptimizationJob, and only the controller logs would show why.
	if cfg.OptimizationJob != nil && cfg.OptimizationJob.SearchAlgorithm != nil && cfg.OptimizationJob.SearchAlgorithm.Resources != nil {
		resources := cfg.OptimizationJob.SearchAlgorithm.Resources
		path := field.NewPath("optimizationJob", "searchAlgorithm", "resources")
		if len(resources.Claims) > 0 {
			allErrs = append(allErrs, field.Forbidden(path.Child("claims"), "claims are not supported"))
		}
		for name, limit := range resources.Limits {
			if limit.Sign() < 0 {
				allErrs = append(allErrs, field.Invalid(path.Child("limits").Key(string(name)), limit.String(), "must be greater than or equal to 0"))
			}
		}
		for name, request := range resources.Requests {
			if request.Sign() < 0 {
				allErrs = append(allErrs, field.Invalid(path.Child("requests").Key(string(name)), request.String(), "must be greater than or equal to 0"))
			}
			if limit, ok := resources.Limits[name]; ok && request.Cmp(limit) > 0 {
				allErrs = append(allErrs, field.Invalid(path.Child("requests").Key(string(name)), request.String(), fmt.Sprintf("must be less than or equal to %s limit of %s", name, limit.String())))
			}
		}
	}

	// Metrics authentication sends bearer tokens to the metrics endpoint, so it
	// must not be served over plain HTTP. The Helm chart enforces the same rule.
	if cfg.Metrics.Auth != nil && ptr.Deref(cfg.Metrics.Auth.Enabled, false) && !ptr.Deref(cfg.Metrics.SecureServing, true) {
		allErrs = append(allErrs, field.Invalid(field.NewPath("metrics", "auth", "enabled"), true, "requires metrics.secureServing to be true"))
	}

	// Validate TLS options: versions, cipher suites, and curve preferences
	// must be recognized by this build, otherwise controller startup fails
	// instead of silently ignoring the unrecognized values.
	allErrs = append(allErrs, tlsconfig.Validate(cfg.TLS, field.NewPath("tls"))...)

	return allErrs
}
