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
	"sync"
	"time"

	"golang.org/x/time/rate"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/flowcontrol"
	"k8s.io/utils/clock"
	"k8s.io/utils/lru"
)

const (
	// trainJobQPS and trainJobBurst limit how often the status of a single TrainJob is updated.
	// Clients are expected to report at most once every 5 seconds, so only TrainJobs which report
	// from many nodes, or on every training step, are limited.
	trainJobQPS   = 1
	trainJobBurst = 5

	// maxTrackedTrainJobs bounds the memory used to track TrainJobs. The least recently updated
	// TrainJob is forgotten first, which only gives it a full burst again.
	maxTrackedTrainJobs = 4096

	// maxClientWait bounds how long a request queues for the status server's Kubernetes client.
	// Training loops commonly block on status updates, so they must fail fast under overload.
	maxClientWait = time.Second

	// retryAfterSeconds is the delay suggested to clients whose request is rate limited.
	retryAfterSeconds = 1
)

// trainJobRateLimiter limits the status updates of each TrainJob independently, so that one
// TrainJob cannot use up the Kubernetes client rate limits shared by all the TrainJobs.
type trainJobRateLimiter struct {
	clock clock.PassiveClock

	// mu makes looking up and adding a limiter atomic.
	mu       sync.Mutex
	limiters *lru.Cache
}

func newTrainJobRateLimiter(c clock.PassiveClock) *trainJobRateLimiter {
	return &trainJobRateLimiter{
		clock:    c,
		limiters: lru.New(maxTrackedTrainJobs),
	}
}

// isLimited returns whether the TrainJob has used up its budget, without consuming any of it.
// It is safe to call for unauthorized requests: they can neither spend the budget of a TrainJob
// nor grow the set of tracked TrainJobs.
func (l *trainJobRateLimiter) isLimited(trainJob types.NamespacedName) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	limiter, ok := l.limiters.Get(trainJob)
	return ok && limiter.(*rate.Limiter).TokensAt(l.clock.Now()) < 1
}

// tryAccept consumes the budget of the TrainJob for one update, and returns false if there is
// none left. It must only be called for authorized requests.
func (l *trainJobRateLimiter) tryAccept(trainJob types.NamespacedName) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	limiter, ok := l.limiters.Get(trainJob)
	if !ok {
		limiter = rate.NewLimiter(trainJobQPS, trainJobBurst)
		l.limiters.Add(trainJob, limiter)
	}
	return limiter.(*rate.Limiter).AllowN(l.clock.Now(), 1)
}

// boundedWaitRateLimiter is a Kubernetes client rate limiter which rejects a request with a
// TooManyRequests error, instead of queueing it, when it would have to wait longer than maxWait.
type boundedWaitRateLimiter struct {
	flowcontrol.RateLimiter
	maxWait time.Duration
}

var _ flowcontrol.RateLimiter = &boundedWaitRateLimiter{}

func (l *boundedWaitRateLimiter) Wait(ctx context.Context) error {
	waitCtx, cancel := context.WithTimeout(ctx, l.maxWait)
	defer cancel()
	if err := l.RateLimiter.Wait(waitCtx); err != nil {
		// Preserve the cancellation of the request itself.
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return apierrors.NewTooManyRequests("The status server is overloaded", retryAfterSeconds)
	}
	return nil
}
