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

// Package cachemigration holds temporary helpers for migrating pre-upgrade
// TrainJob ConfigMaps and Secrets that lack constants.LabelTrainJobName
// (issue #3374). Remove this package once pre-label TrainJobs are no longer
// supported.
package cachemigration

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	"github.com/kubeflow/trainer/v2/pkg/constants"
)

// APIReaderProvider exposes an uncached API reader alongside a cached client.
type APIReaderProvider interface {
	APIReader() client.Reader
}

type clientWithAPIReader struct {
	client.Client
	apiReader client.Reader
}

func (c *clientWithAPIReader) APIReader() client.Reader {
	return c.apiReader
}

// WithAPIReader wraps c with an uncached apiReader for cache-miss fallback reads.
func WithAPIReader(c client.Client, apiReader client.Reader) client.Client {
	if apiReader == nil {
		return c
	}
	return &clientWithAPIReader{Client: c, apiReader: apiReader}
}

// GetWithFallback reads key via c, falling back to the uncached APIReader on NotFound.
func GetWithFallback(ctx context.Context, c client.Client, key client.ObjectKey, obj client.Object) error {
	err := c.Get(ctx, key, obj)
	if apierrors.IsNotFound(err) {
		if p, ok := c.(APIReaderProvider); ok && p.APIReader() != nil {
			return p.APIReader().Get(ctx, key, obj)
		}
	}
	return err
}

// EnsureTrainJobLabel patches constants.LabelTrainJobName onto obj if missing,
// preserving existing spec/data and owner metadata.
func EnsureTrainJobLabel(ctx context.Context, c client.Client, obj client.Object, trainJobName string) error {
	existingLabels := obj.GetLabels()
	if existingLabels != nil && existingLabels[constants.LabelTrainJobName] == trainJobName {
		return nil
	}
	orig := obj.DeepCopyObject().(client.Object)
	updated := make(map[string]string, len(existingLabels)+1)
	for k, v := range existingLabels {
		updated[k] = v
	}
	updated[constants.LabelTrainJobName] = trainJobName
	obj.SetLabels(updated)
	return c.Patch(ctx, obj, client.MergeFrom(orig))
}

// GetOrMigrateTrainJobSecret checks whether the TrainJob-owned Secret exists in
// the cache, falling back to the uncached APIReader for pre-upgrade unlabeled
// Secrets and backfilling constants.LabelTrainJobName while preserving key data.
func GetOrMigrateTrainJobSecret(ctx context.Context, c client.Client, key client.ObjectKey, trainJob *trainer.TrainJob) error {
	secret := &corev1.Secret{}
	if err := c.Get(ctx, key, secret); err != nil {
		if !apierrors.IsNotFound(err) {
			return err
		}
		p, ok := c.(APIReaderProvider)
		if !ok || p.APIReader() == nil {
			return err
		}
		if uncachedErr := p.APIReader().Get(ctx, key, secret); uncachedErr != nil {
			return uncachedErr
		}
		if owner := metav1.GetControllerOf(secret); owner != nil && owner.UID == trainJob.UID {
			if patchErr := EnsureTrainJobLabel(ctx, c, secret, trainJob.Name); patchErr != nil {
				return fmt.Errorf("labeling SSH Auth secret: %w", patchErr)
			}
		}
	}
	return nil
}
