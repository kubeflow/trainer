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

package statusserver

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/flowcontrol"
	testingclock "k8s.io/utils/clock/testing"
)

func TestTrainJobRateLimiter(t *testing.T) {
	trainJob := types.NamespacedName{Namespace: "default", Name: "test-job"}

	cases := map[string]struct {
		// updates are the updates accepted, or not, before the clock advances.
		updates     []types.NamespacedName
		advance     time.Duration
		wantLimited bool
	}{
		"train job without updates is not limited": {},
		"train job with budget left is not limited": {
			updates: slices.Repeat([]types.NamespacedName{trainJob}, trainJobBurst-1),
		},
		"train job which used its burst is limited": {
			updates:     slices.Repeat([]types.NamespacedName{trainJob}, trainJobBurst),
			wantLimited: true,
		},
		"train job is limited until its budget refills": {
			updates:     slices.Repeat([]types.NamespacedName{trainJob}, trainJobBurst),
			advance:     time.Second/trainJobQPS - time.Millisecond,
			wantLimited: true,
		},
		"train job is no longer limited once its budget refills": {
			updates: slices.Repeat([]types.NamespacedName{trainJob}, trainJobBurst),
			advance: time.Second / trainJobQPS,
		},
		"rejected updates do not delay the refill": {
			updates: slices.Repeat([]types.NamespacedName{trainJob}, 10*trainJobBurst),
			advance: time.Second / trainJobQPS,
		},
		"train job is not limited by another one in the same namespace": {
			updates: slices.Repeat([]types.NamespacedName{{Namespace: "default", Name: "other-job"}}, 10*trainJobBurst),
		},
		"train job is not limited by one with the same name in another namespace": {
			updates: slices.Repeat([]types.NamespacedName{{Namespace: "other", Name: "test-job"}}, 10*trainJobBurst),
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			clock := testingclock.NewFakePassiveClock(time.Now())
			limiter := newTrainJobRateLimiter(clock)
			for _, key := range tc.updates {
				limiter.tryAccept(key)
			}
			clock.SetTime(clock.Now().Add(tc.advance))

			// Checking the limit repeatedly must not consume the budget.
			for range 2 * trainJobBurst {
				if got := limiter.isLimited(trainJob); got != tc.wantLimited {
					t.Fatalf("isLimited() = %v, want %v", got, tc.wantLimited)
				}
			}
			if got := limiter.tryAccept(trainJob); got == tc.wantLimited {
				t.Errorf("tryAccept() = %v, want %v", got, !tc.wantLimited)
			}
		})
	}
}

func TestTrainJobRateLimiterTracksOnlyAcceptedTrainJobs(t *testing.T) {
	limiter := newTrainJobRateLimiter(testingclock.NewFakePassiveClock(time.Now()))

	limiter.isLimited(types.NamespacedName{Namespace: "default", Name: "unauthorized"})
	if got := limiter.limiters.Len(); got != 0 {
		t.Errorf("Unexpected tracked train jobs after isLimited(): got %d, want 0", got)
	}

	limiter.tryAccept(types.NamespacedName{Namespace: "default", Name: "authorized"})
	if got := limiter.limiters.Len(); got != 1 {
		t.Errorf("Unexpected tracked train jobs after tryAccept(): got %d, want 1", got)
	}
}

func TestBoundedWaitRateLimiterWait(t *testing.T) {
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	cases := map[string]struct {
		ctx context.Context
		// qps is the refill rate of a limiter whose burst of 1 is already used.
		qps         float32
		maxWait     time.Duration
		wantTooMany bool
		wantErr     error
	}{
		"request which can be sent within the maximum wait is accepted": {
			ctx:     context.Background(),
			qps:     1000,
			maxWait: time.Minute,
		},
		"request which would exceed the maximum wait is rejected": {
			ctx:         context.Background(),
			qps:         0.001,
			maxWait:     time.Second,
			wantTooMany: true,
		},
		"cancelled request keeps its own error": {
			ctx:     canceledCtx,
			qps:     0.001,
			maxWait: time.Second,
			wantErr: context.Canceled,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			limiter := &boundedWaitRateLimiter{
				RateLimiter: flowcontrol.NewTokenBucketRateLimiter(tc.qps, 1),
				maxWait:     tc.maxWait,
			}
			if !limiter.TryAccept() {
				t.Fatal("Failed to use the burst of the rate limiter")
			}

			err := limiter.Wait(tc.ctx)

			if got := apierrors.IsTooManyRequests(err); got != tc.wantTooMany {
				t.Errorf("IsTooManyRequests(%v) = %v, want %v", err, got, tc.wantTooMany)
			}
			if !tc.wantTooMany {
				if diff := cmp.Diff(tc.wantErr, err, cmpopts.EquateErrors()); diff != "" {
					t.Errorf("Unexpected error (-want,+got):\n%s", diff)
				}
			}
		})
	}
}
