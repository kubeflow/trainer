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
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"

	configapi "github.com/kubeflow/trainer/v2/pkg/apis/config/v1alpha1"
)

// fakeManager records the registered checks. RegisterProbes calls no other
// method, so the embedded nil Manager is never dereferenced.
type fakeManager struct {
	ctrl.Manager
	healthz healthz.Checker
	readyz  healthz.Checker
}

func (f *fakeManager) AddHealthzCheck(_ string, check healthz.Checker) error {
	f.healthz = check
	return nil
}

func (f *fakeManager) AddReadyzCheck(_ string, check healthz.Checker) error {
	f.readyz = check
	return nil
}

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
			if err := RegisterProbes(nil, cfg, nil); err == nil {
				t.Error("Expected an error when the status server port is unset, got nil")
			}
		})
	}
}

func TestRegisterProbes(t *testing.T) {
	cases := map[string]struct {
		certsReady    bool
		nilCertsReady bool
		serverRunning bool
		wantLive      bool
		wantReady     bool
	}{
		"waiting for certificates is live but not ready": {
			wantLive: true,
		},
		"server down after certificates are ready is neither live nor ready": {
			certsReady: true,
		},
		"server running is live and ready": {
			certsReady:    true,
			serverRunning: true,
			wantLive:      true,
			wantReady:     true,
		},
		"nil certsReady channel probes the server immediately": {
			nilCertsReady: true,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.NotFoundHandler())
			t.Cleanup(srv.Close)
			port := srv.Listener.Addr().(*net.TCPAddr).Port
			if !tc.serverRunning {
				srv.Close()
			}

			var certsReady chan struct{}
			if !tc.nilCertsReady {
				certsReady = make(chan struct{})
				if tc.certsReady {
					close(certsReady)
				}
			}

			mgr := &fakeManager{}
			if err := RegisterProbes(mgr, &configapi.StatusServer{Port: ptr.To(int32(port))}, certsReady); err != nil {
				t.Fatalf("Unexpected error: %v", err)
			}

			if err := mgr.healthz(nil); (err == nil) != tc.wantLive {
				t.Errorf("Unexpected healthz result: want live %v, got error: %v", tc.wantLive, err)
			}
			if err := mgr.readyz(nil); (err == nil) != tc.wantReady {
				t.Errorf("Unexpected readyz result: want ready %v, got error: %v", tc.wantReady, err)
			}
		})
	}
}
