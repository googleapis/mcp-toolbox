// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package resources_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/resources"
	"github.com/googleapis/mcp-toolbox/internal/util"
)

func TestDynamicUIResource(t *testing.T) {
	called := false
	expectedHTML := "<html><body>Dynamic Content</body></html>"
	csp := &resources.CSPConfig{
		ConnectDomains:  []string{"https://api.example.com"},
		ResourceDomains: []string{"https://cdn.example.com"},
	}
	prefersBorder := true

	res := resources.NewDynamicUIResource(
		"test_dynamic_ui",
		"ui://test/dynamic.html",
		"Test dynamic UI resource",
		csp,
		&prefersBorder,
		func(ctx context.Context) (string, error) {
			called = true
			return expectedHTML, nil
		},
	)

	if res.GetName() != "test_dynamic_ui" {
		t.Errorf("Expected name 'test_dynamic_ui', got %q", res.GetName())
	}
	if res.GetURI() != "ui://test/dynamic.html" {
		t.Errorf("Expected URI 'ui://test/dynamic.html', got %q", res.GetURI())
	}
	if res.GetMimeType() != "text/html;profile=mcp-app" {
		t.Errorf("Expected mimeType 'text/html;profile=mcp-app', got %q", res.GetMimeType())
	}
	if res.GetSize() != nil {
		t.Errorf("Expected GetSize() to be nil, got %v", res.GetSize())
	}

	uiMeta := res.GetResourceUIMetadata()
	if uiMeta == nil {
		t.Fatalf("Expected GetResourceUIMetadata() to not be nil")
	}

	content, err := res.Read(context.Background(), nil)
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	if !called {
		t.Errorf("Expected readFunc to be called")
	}
	if content != expectedHTML {
		t.Errorf("Expected content %q, got %v", expectedHTML, content)
	}
}

func TestDynamicUIResource_CSPConcurrency(t *testing.T) {
	csp := &resources.CSPConfig{
		ConnectDomains: []string{"https://api.example.com"},
	}
	prefersBorder := true
	res := resources.NewDynamicUIResource(
		"test_dynamic_ui",
		"ui://test/dynamic.html",
		"Test dynamic UI resource",
		csp,
		&prefersBorder,
		func(ctx context.Context) (string, error) {
			return "<html></html>", nil
		},
	)

	newCSP := &resources.CSPConfig{
		ConnectDomains: []string{"https://new.example.com"},
	}
	res.SetCSP(newCSP)
	gotCSP := res.GetCSP()
	if gotCSP == nil || len(gotCSP.ConnectDomains) != 1 || gotCSP.ConnectDomains[0] != "https://new.example.com" {
		t.Errorf("Expected ConnectDomains to be ['https://new.example.com'], got %v", gotCSP)
	}

	done := make(chan struct{})
	go func() {
		for i := 0; i < 100; i++ {
			res.SetCSP(&resources.CSPConfig{
				ConnectDomains: []string{"https://concurrent.example.com"},
			})
		}
		close(done)
	}()

	for i := 0; i < 100; i++ {
		_ = res.GetCSP()
		_ = res.GetResourceUIMetadata()
	}
	<-done
}

func TestDynamicUIResource_AuthRequired(t *testing.T) {
	called := false
	res := resources.NewDynamicUIResource(
		"auth_ui",
		"ui://test/auth.html",
		"Authenticated dynamic UI resource",
		nil,
		nil,
		func(ctx context.Context) (string, error) {
			called = true
			return "<html>secret</html>", nil
		},
	)

	if got := res.GetAuthRequired(); len(got) != 0 {
		t.Fatalf("expected empty default AuthRequired, got %v", got)
	}

	input := []string{"my-google-auth"}
	res.SetAuthRequired(input)
	input[0] = "mutated"

	if diff := cmp.Diff([]string{"my-google-auth"}, res.GetAuthRequired()); diff != "" {
		t.Fatalf("GetAuthRequired() mismatch (-want +got):\n%s", diff)
	}

	// Reading without verified auth services in context fails closed.
	_, err := res.Read(context.Background(), nil)
	if err == nil {
		t.Fatal("expected unauthorized error when AuthRequired is non-empty")
	}
	var csErr *util.ClientServerError
	if !errors.As(err, &csErr) || csErr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 ClientServerError, got %T: %v", err, err)
	}
	if called {
		t.Fatal("expected ReadFunc not to be invoked when unauthorized")
	}

	// Wrong verified auth service still fails.
	wrongCtx := util.WithVerifiedAuthServices(context.Background(), []string{"other-auth"})
	if _, err := res.Read(wrongCtx, nil); err == nil {
		t.Fatal("expected error for non-matching verified auth service")
	}
	if called {
		t.Fatal("expected ReadFunc not to be invoked for wrong auth service")
	}

	// Matching verified auth service succeeds.
	authCtx := util.WithVerifiedAuthServices(context.Background(), []string{"my-google-auth"})
	content, err := res.Read(authCtx, nil)
	if err != nil {
		t.Fatalf("expected authorized Read to succeed, got %v", err)
	}
	if !called || content != "<html>secret</html>" {
		t.Fatalf("unexpected Read result: called=%v content=%v", called, content)
	}
}
