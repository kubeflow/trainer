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

package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"

	"github.com/kubeflow/trainer/v2/pkg/config"
)

func TestSetupProbeEndpoints(t *testing.T) {
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(apiServer.Close)

	probeAddr := freeTCPAddr(t)
	tmpDir := t.TempDir()
	enabledCfgPath := filepath.Join(tmpDir, "enabled.yaml")
	if err := os.WriteFile(enabledCfgPath, []byte(fmt.Sprintf(`
apiVersion: config.trainer.kubeflow.org/v1alpha1
kind: Configuration
health:
  healthProbeBindAddress: %q
`, probeAddr)), os.FileMode(0600)); err != nil {
		t.Fatal(err)
	}

	disabledCfgPath := filepath.Join(tmpDir, "disabled.yaml")
	if err := os.WriteFile(disabledCfgPath, []byte(`
apiVersion: config.trainer.kubeflow.org/v1alpha1
kind: Configuration
health:
  healthProbeBindAddress: "0"
`), os.FileMode(0600)); err != nil {
		t.Fatal(err)
	}

	t.Run("serves fixed /healthz and /readyz paths when enabled", func(t *testing.T) {
		options, _, err := config.Load(scheme, enabledCfgPath)
		if err != nil {
			t.Fatalf("config.Load() error = %v", err)
		}

		mgr, err := ctrl.NewManager(&rest.Config{Host: apiServer.URL}, options)
		if err != nil {
			t.Fatalf("ctrl.NewManager() error = %v", err)
		}

		certsReady := make(chan struct{})
		setupProbeEndpoints(mgr, certsReady, options)

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		errCh := make(chan error, 1)
		go func() {
			errCh <- mgr.Start(ctx)
		}()

		client := &http.Client{Timeout: time.Second}
		waitForHTTPStatus(t, client, fmt.Sprintf("http://%s/healthz", probeAddr), http.StatusOK)
		waitForHTTPStatus(t, client, fmt.Sprintf("http://%s/readyz", probeAddr), http.StatusInternalServerError)

		cancel()
		if err := <-errCh; err != nil {
			t.Fatalf("mgr.Start() error = %v", err)
		}
	})

	t.Run("allows disabling health probes via bind address 0", func(t *testing.T) {
		options, _, err := config.Load(scheme, disabledCfgPath)
		if err != nil {
			t.Fatalf("config.Load() error = %v", err)
		}
		if options.HealthProbeBindAddress != "0" {
			t.Fatalf("HealthProbeBindAddress = %q, want %q", options.HealthProbeBindAddress, "0")
		}

		mgr, err := ctrl.NewManager(&rest.Config{Host: apiServer.URL}, options)
		if err != nil {
			t.Fatalf("ctrl.NewManager() error = %v", err)
		}

		certsReady := make(chan struct{})
		setupProbeEndpoints(mgr, certsReady, options)

		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := mgr.Start(ctx); err != nil {
			t.Fatalf("mgr.Start() with disabled probes error = %v", err)
		}
	})
}

func freeTCPAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() error = %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func waitForHTTPStatus(t *testing.T, client *http.Client, url string, wantStatus int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := client.Get(url)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == wantStatus {
				return
			}
			t.Fatalf("GET %s status = %d, want %d", url, resp.StatusCode, wantStatus)
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", url)
}
