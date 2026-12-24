/*
Copyright 2024 The Kubeflow Authors.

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

package controller

import (
	"context"
	"testing"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"

	"github.com/kubeflow/trainer/v2/test/integration/framework"
	"github.com/kubeflow/trainer/v2/test/util"
)

var (
	cfg       *rest.Config
	k8sClient client.Client
	ctx       context.Context
	fwk       *framework.Framework
)

func TestAPIs(t *testing.T) {
	gomega.RegisterFailHandler(ginkgo.Fail)

	ginkgo.RunSpecs(t, "Kubeflow Trainer Controllers Suite")
}

// reconcileCount returns how many times the named controller has reconciled so far, summed over
// all results, as reported by the controller_runtime_reconcile_total metric.
func reconcileCount(g gomega.Gomega, controllerName string) float64 {
	families, err := ctrlmetrics.Registry.Gather()
	g.Expect(err).ShouldNot(gomega.HaveOccurred())
	var count float64
	for _, family := range families {
		if family.GetName() != "controller_runtime_reconcile_total" {
			continue
		}
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if label.GetName() == "controller" && label.GetValue() == controllerName {
					count += metric.GetCounter().GetValue()
				}
			}
		}
	}
	return count
}

// reconcileSettleWindow is how long a reconcile count must stay unchanged to count as settled,
// and how long the tests watch for unexpected reconciles. It is longer than the 1s requeue the
// OptimizationJob controller schedules after creating trials.
const reconcileSettleWindow = 2 * util.ConsistentDuration

// waitForReconcileCountToSettle waits until the named controller has not reconciled for
// reconcileSettleWindow, and returns its reconcile count at that point.
func waitForReconcileCountToSettle(controllerName string) float64 {
	count := -1.0
	gomega.EventuallyWithOffset(1, func(g gomega.Gomega) {
		previous := count
		count = reconcileCount(g, controllerName)
		g.Expect(count).Should(gomega.Equal(previous))
	}, 4*reconcileSettleWindow, reconcileSettleWindow).Should(gomega.Succeed())
	return count
}
