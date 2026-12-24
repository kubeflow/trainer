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

package statusserver

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"

	configapi "github.com/kubeflow/trainer/v2/pkg/apis/config/v1alpha1"
)

func TestProbeChecker(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	checker := probeChecker(srv.Listener.Addr().String())

	if err := checker(nil); err != nil {
		t.Fatalf("Unexpected error from probe checker while the server is serving: %v", err)
	}

	srv.Close()

	if err := checker(nil); err == nil {
		t.Error("Expected an error from probe checker after the server stopped, got nil")
	}
}

func TestRegisterProbesValidatesConfig(t *testing.T) {
	cases := map[string]*configapi.StatusServer{
		"nil config":                      nil,
		"empty config":                    {},
		"config without an explicit port": {QPS: ptr.To[float32](5)},
	}
	for name, cfg := range cases {
		t.Run(name, func(t *testing.T) {
			// The manager is never dereferenced, the port validation runs first.
			if err := RegisterProbes(nil, cfg); err == nil {
				t.Error("Expected an error when the status server port is unset, got nil")
			}
		})
	}
}

func TestClientConfig(t *testing.T) {
	cases := map[string]struct {
		mgrCfg    rest.Config
		cfg       configapi.StatusServer
		wantQPS   float32
		wantBurst int
		unlimited bool
	}{
		"status server limits override the manager limits": {
			mgrCfg:    rest.Config{QPS: 50, Burst: 100},
			cfg:       configapi.StatusServer{QPS: ptr.To[float32](7), Burst: ptr.To[int32](3)},
			wantQPS:   7,
			wantBurst: 3,
		},
		"unset limits are inherited from the manager": {
			mgrCfg:    rest.Config{QPS: 50, Burst: 100},
			wantQPS:   50,
			wantBurst: 100,
		},
		"zero limits use the client-go defaults": {
			mgrCfg:    rest.Config{QPS: 50, Burst: 100},
			cfg:       configapi.StatusServer{QPS: ptr.To[float32](0), Burst: ptr.To[int32](0)},
			wantQPS:   rest.DefaultQPS,
			wantBurst: rest.DefaultBurst,
		},
		"negative manager QPS disables rate limiting": {
			mgrCfg:    rest.Config{QPS: -1},
			unlimited: true,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			wantMgrCfg := tc.mgrCfg

			got := clientConfig(&tc.mgrCfg, &tc.cfg)

			if tc.mgrCfg.QPS != wantMgrCfg.QPS || tc.mgrCfg.Burst != wantMgrCfg.Burst || tc.mgrCfg.RateLimiter != nil {
				t.Error("The manager rest config must not be modified")
			}
			if tc.unlimited {
				if got.RateLimiter != nil {
					t.Error("Expected no rate limiter")
				}
				return
			}
			limiter, ok := got.RateLimiter.(*boundedWaitRateLimiter)
			if !ok {
				t.Fatalf("Unexpected rate limiter: %T", got.RateLimiter)
			}
			if limiter.maxWait != maxClientWait {
				t.Errorf("maxWait = %v, want %v", limiter.maxWait, maxClientWait)
			}
			if limiter.QPS() != tc.wantQPS {
				t.Errorf("QPS() = %v, want %v", limiter.QPS(), tc.wantQPS)
			}
			gotBurst := 0
			for gotBurst <= tc.wantBurst && limiter.TryAccept() {
				gotBurst++
			}
			// A slow test run can refill the limiter, but never by less than its burst.
			if gotBurst < tc.wantBurst {
				t.Errorf("Unexpected burst: got %d, want %d", gotBurst, tc.wantBurst)
			}
		})
	}
}
