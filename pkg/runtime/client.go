/*
Copyright 2026 The Kubeflow Authors.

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

package runtime

import (
	"context"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/kubeflow/trainer/v2/pkg/constants"
)

// APIReaderProvider exposes an uncached API reader alongside a cached client.
// Runtimes and plugins with filtered caches use it on cache misses to read
// pre-upgrade objects that do not yet carry cache selector labels.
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

// WithAPIReader wraps c with an uncached apiReader accessible via UncachedReader.
func WithAPIReader(c client.Client, apiReader client.Reader) client.Client {
	if apiReader == nil {
		return c
	}
	return &clientWithAPIReader{Client: c, apiReader: apiReader}
}

// UncachedReader returns an uncached client.Reader if c implements APIReaderProvider,
// or nil otherwise.
func UncachedReader(c client.Client) client.Reader {
	if p, ok := c.(APIReaderProvider); ok {
		return p.APIReader()
	}
	return nil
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
