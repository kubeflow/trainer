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
	"context"
	"testing"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/config"
	jobsetv1alpha2 "sigs.k8s.io/jobset/api/jobset/v1alpha2"

	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
)

var (
	k8sClient client.Client
	ctx       context.Context
)

// The suite runs twice against one cluster, driven by hack/e2e-upgrade.sh:
// with --label-filter=pre-upgrade on the last release, then with
// --label-filter=post-upgrade after the control plane is upgraded.
func TestUpgrade(t *testing.T) {
	gomega.RegisterFailHandler(ginkgo.Fail)
	ginkgo.RunSpecs(t, "Kubeflow Trainer Upgrade E2E Suite")
}

var _ = ginkgo.BeforeSuite(func() {
	ctx = context.Background()
	cfg := config.GetConfigOrDie()

	gomega.Expect(trainer.AddToScheme(scheme.Scheme)).To(gomega.Succeed())
	gomega.Expect(jobsetv1alpha2.AddToScheme(scheme.Scheme)).To(gomega.Succeed())

	var err error
	k8sClient, err = client.New(cfg, client.Options{Scheme: scheme.Scheme})
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
})
