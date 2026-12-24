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
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	testingclock "k8s.io/utils/clock/testing"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	configapi "github.com/kubeflow/trainer/v2/pkg/apis/config/v1alpha1"
	trainer "github.com/kubeflow/trainer/v2/pkg/apis/trainer/v1alpha1"
	trainerv1alpha1ac "github.com/kubeflow/trainer/v2/pkg/client/applyconfiguration/trainer/v1alpha1"
	utiltesting "github.com/kubeflow/trainer/v2/pkg/util/testing"
)

type fakeAuthorizer struct {
	authorized bool
	err        error
}

func (f fakeAuthorizer) Init(_ context.Context) error {
	return nil
}

func (f fakeAuthorizer) Authorize(_ context.Context, _, _, _ string) (bool, error) {
	return f.authorized, f.err
}

func newTestServer(t *testing.T, cfg *configapi.StatusServer, authorizer TokenAuthorizer, objs ...client.Object) *httptest.Server {
	t.Helper()

	fakeClient := utiltesting.NewClientBuilder().
		WithObjects(objs...).
		WithStatusSubresource(objs...).
		Build()

	srv, err := NewServer(fakeClient, cfg, &tls.Config{}, authorizer)
	if err != nil {
		t.Fatalf("NewServer() error: %v", err)
	}

	return httptest.NewServer(srv.httpServer.Handler)
}

// serverLifecycleTimeout bounds how long the server lifecycle test waits for the server to
// start serving and to stop again.
const serverLifecycleTimeout = 30 * time.Second

// TestServerStartReturnsAfterContextCancel guards the invariant that Start returns
// once its context is cancelled. Nothing but Start's own goroutine closes the
// shutdown channel it waits on, so a regression there leaves the server runnable
// blocked forever and the manager never finishes stopping.
func TestServerStartReturnsAfterContextCancel(t *testing.T) {
	// Reuse the localhost certificate httptest ships with, so that the server can
	// serve real TLS without this test having to mint a certificate of its own.
	certSrv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(certSrv.Close)

	srv, err := NewServer(
		utiltesting.NewClientBuilder().Build(),
		&configapi.StatusServer{Port: ptr.To(freeLoopbackPort(t))},
		&tls.Config{Certificates: certSrv.TLS.Certificates},
		fakeAuthorizer{authorized: true},
	)
	if err != nil {
		t.Fatalf("NewServer() error: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- srv.Start(ctx) }()

	// Wait for the server to serve before stopping it, so that the shutdown path
	// under test is the one that runs in production.
	isServing := probeChecker(srv.httpServer.Addr)
	deadline := time.Now().Add(serverLifecycleTimeout)
	for isServing(nil) != nil {
		if time.Now().After(deadline) {
			t.Fatal("Timed out waiting for the status server to accept TLS connections")
		}
		time.Sleep(20 * time.Millisecond)
	}

	cancel()

	select {
	case err := <-stopped:
		if err != nil {
			t.Errorf("Start() error after context cancellation: %v", err)
		}
	case <-time.After(serverLifecycleTimeout):
		t.Fatal("Start() did not return after its context was cancelled")
	}
}

// freeLoopbackPort reserves a port from the kernel and releases it again, so the
// caller can bind it. This is racy in principle but reliable enough for a test.
func freeLoopbackPort(t *testing.T) int32 {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to reserve a free port: %v", err)
	}
	port := int32(ln.Addr().(*net.TCPAddr).Port)
	if err := ln.Close(); err != nil {
		t.Fatalf("Failed to release the reserved port: %v", err)
	}

	return port
}

func TestServerErrorResponses(t *testing.T) {
	cases := map[string]struct {
		url          string
		body         string
		chunked      bool
		authorized   bool
		authorizeErr error
		wantResponse *metav1.Status
	}{
		"authorization failure fails with 500 internal error": {
			url:          "/apis/trainer.kubeflow.org/v1alpha1/namespaces/default/trainjobs/test-job/status",
			authorizeErr: errors.New("failed to review token: connection refused"),
			wantResponse: &metav1.Status{
				Status:  metav1.StatusFailure,
				Message: "Internal error",
				Reason:  metav1.StatusReasonInternalError,
				Code:    http.StatusInternalServerError,
			},
		},
		"unauthorized fails with 403 unauthorized": {
			url:        "/apis/trainer.kubeflow.org/v1alpha1/namespaces/default/trainjobs/test-job/status",
			authorized: false,
			wantResponse: &metav1.Status{
				Status:  metav1.StatusFailure,
				Message: "Forbidden",
				Reason:  metav1.StatusReasonForbidden,
				Code:    http.StatusForbidden,
			},
		},
		"invalid payload fails with 422 unprocessable entity": {
			url:        "/apis/trainer.kubeflow.org/v1alpha1/namespaces/default/trainjobs/test-job/status",
			body:       `invalid payload`,
			authorized: true,
			wantResponse: &metav1.Status{
				Status:  metav1.StatusFailure,
				Message: "Invalid payload",
				Reason:  metav1.StatusReasonInvalid,
				Code:    http.StatusUnprocessableEntity,
			},
		},
		"multiple JSON values fail with 422 unprocessable entity": {
			url:        "/apis/trainer.kubeflow.org/v1alpha1/namespaces/default/trainjobs/test-job/status",
			body:       `{}{}`,
			authorized: true,
			wantResponse: &metav1.Status{
				Status:  metav1.StatusFailure,
				Message: "Invalid payload",
				Reason:  metav1.StatusReasonInvalid,
				Code:    http.StatusUnprocessableEntity,
			},
		},
		"trailing invalid data fails with 422 unprocessable entity": {
			url:        "/apis/trainer.kubeflow.org/v1alpha1/namespaces/default/trainjobs/test-job/status",
			body:       `{} invalid payload`,
			authorized: true,
			wantResponse: &metav1.Status{
				Status:  metav1.StatusFailure,
				Message: "Invalid payload",
				Reason:  metav1.StatusReasonInvalid,
				Code:    http.StatusUnprocessableEntity,
			},
		},
		"trailing closing delimiter fails with 422 unprocessable entity": {
			url:        "/apis/trainer.kubeflow.org/v1alpha1/namespaces/default/trainjobs/test-job/status",
			body:       `{}]`,
			authorized: true,
			wantResponse: &metav1.Status{
				Status:  metav1.StatusFailure,
				Message: "Invalid payload",
				Reason:  metav1.StatusReasonInvalid,
				Code:    http.StatusUnprocessableEntity,
			},
		},
		"oversized payload fails with 413 payload too large error": {
			url: "/apis/trainer.kubeflow.org/v1alpha1/namespaces/default/trainjobs/test-job/status",
			// Generate ~1MB payload (exceeds 64kB limit)
			body:       `{"trainerStatus": {"metrics": [` + strings.Repeat(`{"name":"m","value":"0.5"},`, 40000) + `]}}`,
			authorized: true,
			wantResponse: &metav1.Status{
				Status:  metav1.StatusFailure,
				Message: "Payload too large",
				Reason:  metav1.StatusReasonRequestEntityTooLarge,
				Code:    http.StatusRequestEntityTooLarge,
			},
		},
		"oversized chunked payload fails with 413 payload too large error": {
			url: "/apis/trainer.kubeflow.org/v1alpha1/namespaces/default/trainjobs/test-job/status",
			// Generate ~1MB payload (exceeds 64kB limit) without a Content-Length header.
			body:       `{"trainerStatus": {"metrics": [` + strings.Repeat(`{"name":"m","value":"0.5"},`, 40000) + `]}}`,
			chunked:    true,
			authorized: true,
			wantResponse: &metav1.Status{
				Status:  metav1.StatusFailure,
				Message: "Payload too large",
				Reason:  metav1.StatusReasonRequestEntityTooLarge,
				Code:    http.StatusRequestEntityTooLarge,
			},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			existingTrainJob := &trainer.TrainJob{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-job",
					Namespace: "default",
				},
			}
			ts := newTestServer(
				t,
				&configapi.StatusServer{Port: ptr.To[int32](8080)},
				fakeAuthorizer{authorized: tc.authorized, err: tc.authorizeErr},
				existingTrainJob,
			)
			defer ts.Close()

			// Make actual HTTP request
			req, err := http.NewRequest("POST", ts.URL+tc.url, bytes.NewReader([]byte(tc.body)))
			if err != nil {
				t.Fatalf("Failed to create request: %v", err)
			}
			if tc.chunked {
				req.ContentLength = -1
				req.TransferEncoding = []string{"chunked"}
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("HTTP POST failed: %v", err)
			}
			t.Cleanup(func() { _ = resp.Body.Close() })

			if resp.StatusCode != int(tc.wantResponse.Code) {
				t.Errorf("status = %v, want %v", resp.StatusCode, tc.wantResponse.Code)
			}

			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("Failed to read response body: %v", err)
			}

			var got metav1.Status
			if err := json.Unmarshal(body, &got); err != nil {
				t.Fatalf("Failed to unmarshal response: %v", err)
			}

			if diff := cmp.Diff(tc.wantResponse, &got); diff != "" {
				t.Errorf("response mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestServerRateLimitsTrainJobs(t *testing.T) {
	type request struct {
		trainJobName string
		token        string
		wantCode     int
	}
	valid := func(trainJobName string, wantCode int) request {
		return request{trainJobName: trainJobName, token: "valid", wantCode: wantCode}
	}

	cases := map[string]struct {
		requests    []request
		wantReviews int
	}{
		"noisy train job is limited without limiting the others": {
			requests: append(
				slices.Repeat([]request{valid("noisy", http.StatusOK)}, trainJobBurst),
				valid("noisy", http.StatusTooManyRequests),
				valid("noisy", http.StatusTooManyRequests),
				valid("healthy", http.StatusOK),
			),
			// The requests over the limit are rejected before their token is reviewed.
			wantReviews: trainJobBurst + 1,
		},
		"unauthorized requests do not count towards the limit": {
			requests: append(
				slices.Repeat([]request{{trainJobName: "healthy", token: "invalid", wantCode: http.StatusForbidden}}, 2*trainJobBurst),
				valid("healthy", http.StatusOK),
			),
			wantReviews: 2*trainJobBurst + 1,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			authorizer := &tokenAuthorizer{validHeader: "Bearer valid"}
			var trainJobs []client.Object
			for _, name := range []string{"noisy", "healthy"} {
				trainJobs = append(trainJobs, utiltesting.MakeTrainJobWrapper("default", name).Obj())
			}
			fakeClient := utiltesting.NewClientBuilder().WithObjects(trainJobs...).WithStatusSubresource(trainJobs...).Build()
			srv, err := NewServer(fakeClient, &configapi.StatusServer{Port: ptr.To[int32](8080)}, &tls.Config{}, authorizer)
			if err != nil {
				t.Fatalf("NewServer() error: %v", err)
			}
			// Stop the clock, so that the budget never refills during the test.
			srv.rateLimiter = newTrainJobRateLimiter(testingclock.NewFakePassiveClock(time.Now()))

			for i, r := range tc.requests {
				body := `{"trainerStatus":{"progressPercentage":50,"lastUpdatedTime":"2026-01-15T12:00:00Z"}}`
				req := httptest.NewRequest(http.MethodPost, StatusUrl("default", r.trainJobName), strings.NewReader(body))
				req.Header.Set("Authorization", "Bearer "+r.token)
				resp := httptest.NewRecorder()
				srv.httpServer.Handler.ServeHTTP(resp, req)

				if resp.Code != r.wantCode {
					t.Errorf("Request %d: status = %d, want %d: %s", i, resp.Code, r.wantCode, resp.Body)
				}
				wantRetryAfter := ""
				if r.wantCode == http.StatusTooManyRequests {
					wantRetryAfter = "1"
				}
				if got := resp.Header().Get("Retry-After"); got != wantRetryAfter {
					t.Errorf("Request %d: Retry-After = %q, want %q", i, got, wantRetryAfter)
				}
			}
			if authorizer.calls != tc.wantReviews {
				t.Errorf("Unexpected number of authorized requests: got %d, want %d", authorizer.calls, tc.wantReviews)
			}
		})
	}
}

// tokenAuthorizer authorizes a single Authorization header and counts the requests it receives.
type tokenAuthorizer struct {
	validHeader string
	calls       int
}

func (a *tokenAuthorizer) Init(_ context.Context) error {
	return nil
}

func (a *tokenAuthorizer) Authorize(_ context.Context, authHeader, _, _ string) (bool, error) {
	a.calls++
	return authHeader == a.validHeader, nil
}

func TestServerReportsOverload(t *testing.T) {
	overloaded := fmt.Errorf("client rate limiter Wait returned an error: %w",
		apierrors.NewTooManyRequests("The status server is overloaded", retryAfterSeconds))

	cases := map[string]struct {
		authorizeErr error
		applyErr     error
	}{
		"token review is rate limited":  {authorizeErr: overloaded},
		"status update is rate limited": {applyErr: overloaded},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fakeClient := utiltesting.NewClientBuilder().
				WithInterceptorFuncs(interceptor.Funcs{
					SubResourceApply: func(context.Context, client.Client, string, runtime.ApplyConfiguration, ...client.SubResourceApplyOption) error {
						return tc.applyErr
					},
				}).
				Build()
			srv, err := NewServer(fakeClient, &configapi.StatusServer{Port: ptr.To[int32](8080)}, &tls.Config{},
				fakeAuthorizer{authorized: tc.authorizeErr == nil, err: tc.authorizeErr})
			if err != nil {
				t.Fatalf("NewServer() error: %v", err)
			}

			req := httptest.NewRequest(http.MethodPost, StatusUrl("default", "test-job"),
				strings.NewReader(`{"trainerStatus":{"lastUpdatedTime":"2026-01-15T12:00:00Z"}}`))
			resp := httptest.NewRecorder()
			srv.httpServer.Handler.ServeHTTP(resp, req)

			if resp.Code != http.StatusTooManyRequests {
				t.Errorf("status = %d, want %d: %s", resp.Code, http.StatusTooManyRequests, resp.Body)
			}
			var got metav1.Status
			if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil {
				t.Fatalf("Failed to unmarshal response: %v", err)
			}
			want := metav1.Status{
				Status:  metav1.StatusFailure,
				Message: "Too many status updates",
				Reason:  metav1.StatusReasonTooManyRequests,
				Code:    http.StatusTooManyRequests,
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("response mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestToApplyConfig(t *testing.T) {
	fixedTime := metav1.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	cases := map[string]struct {
		req  trainer.UpdateTrainJobStatusRequest
		want *trainerv1alpha1ac.TrainJobStatusApplyConfiguration
	}{
		"nil TrainerStatus returns empty status apply configuration": {
			req:  trainer.UpdateTrainJobStatusRequest{},
			want: trainerv1alpha1ac.TrainJobStatus(),
		},
		"populated TrainerStatus maps all fields": {
			req: trainer.UpdateTrainJobStatusRequest{
				TrainerStatus: &trainer.TrainerStatus{
					ProgressPercentage:        ptr.To[int32](75),
					EstimatedRemainingSeconds: ptr.To[int32](120),
					LastUpdatedTime:           fixedTime,
					Metrics: []trainer.Metric{
						{Name: "loss", Value: "0.25"},
						{Name: "accuracy", Value: "0.95"},
					},
				},
			},
			want: trainerv1alpha1ac.TrainJobStatus().
				WithTrainerStatus(
					trainerv1alpha1ac.TrainerStatus().
						WithProgressPercentage(75).
						WithEstimatedRemainingSeconds(120).
						WithLastUpdatedTime(fixedTime).
						WithMetrics(
							trainerv1alpha1ac.Metric().WithName("loss").WithValue("0.25"),
							trainerv1alpha1ac.Metric().WithName("accuracy").WithValue("0.95"),
						),
				),
		},
		"optional fields omitted when ProgressPercentage is nil": {
			req: trainer.UpdateTrainJobStatusRequest{
				TrainerStatus: &trainer.TrainerStatus{
					EstimatedRemainingSeconds: ptr.To[int32](120),
					LastUpdatedTime:           fixedTime,
					Metrics: []trainer.Metric{
						{Name: "loss", Value: "0.25"},
					},
				},
			},
			want: trainerv1alpha1ac.TrainJobStatus().
				WithTrainerStatus(
					trainerv1alpha1ac.TrainerStatus().
						WithEstimatedRemainingSeconds(120).
						WithLastUpdatedTime(fixedTime).
						WithMetrics(
							trainerv1alpha1ac.Metric().WithName("loss").WithValue("0.25"),
						),
				),
		},
		"optional fields omitted when EstimatedRemainingSeconds is nil": {
			req: trainer.UpdateTrainJobStatusRequest{
				TrainerStatus: &trainer.TrainerStatus{
					ProgressPercentage: ptr.To[int32](75),
					LastUpdatedTime:    fixedTime,
					Metrics: []trainer.Metric{
						{Name: "loss", Value: "0.25"},
					},
				},
			},
			want: trainerv1alpha1ac.TrainJobStatus().
				WithTrainerStatus(
					trainerv1alpha1ac.TrainerStatus().
						WithProgressPercentage(75).
						WithLastUpdatedTime(fixedTime).
						WithMetrics(
							trainerv1alpha1ac.Metric().WithName("loss").WithValue("0.25"),
						),
				),
		},
		"optional fields omitted when ProgressPercentage and EstimatedRemainingSeconds are nil and metrics is empty": {
			req: trainer.UpdateTrainJobStatusRequest{
				TrainerStatus: &trainer.TrainerStatus{
					LastUpdatedTime: fixedTime,
				},
			},
			want: trainerv1alpha1ac.TrainJobStatus().
				WithTrainerStatus(
					trainerv1alpha1ac.TrainerStatus().
						WithLastUpdatedTime(fixedTime),
				),
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := toApplyConfig(tc.req)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("toApplyConfig() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
