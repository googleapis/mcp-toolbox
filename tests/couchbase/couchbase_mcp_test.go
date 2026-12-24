// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package couchbase

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
	tccouchbase "github.com/testcontainers/testcontainers-go/modules/couchbase"
)

func TestCouchbaseMCPListTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)

	// Start Couchbase Container
	cbContainer, err := tccouchbase.Run(ctx, "couchbase/server:7.2.0",
		tccouchbase.WithAdminCredentials(defaultUser, defaultPass),
		tccouchbase.WithBuckets(tccouchbase.NewBucket(defaultBucketName)),
	)
	if err != nil {
		t.Fatalf("failed to start couchbase container: %s", err)
	}
	t.Cleanup(func() {
		if err := cbContainer.Terminate(context.Background()); err != nil {
			t.Logf("failed to terminate container: %s", err)
		}
	})

	connectionString, err := cbContainer.ConnectionString(ctx)
	if err != nil {
		t.Fatalf("failed to get connection string: %s", err)
	}

	// Set up Clouchbase cluster
	cluster, err := initCouchbaseCluster(connectionString, defaultUser, defaultPass)
	if err != nil {
		t.Fatalf("unable to create Couchbase connection: %s", err)
	}
	t.Cleanup(func() {
		if err := cluster.Close(nil); err != nil {
			t.Errorf("failed to close Couchbase cluster: %v", err)
		}
	})

	sourceConfig := getCouchbaseVars(connectionString)
	scopeName := "_default"

	// Prepare Data
	collectionNameParam := "param_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	collectionNameAuth := "auth_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	collectionNameTemplateParam := "template_param_" + strings.ReplaceAll(uuid.New().String(), "-", "")

	paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, paramTestParams := getCouchbaseParamToolInfo(collectionNameParam)
	teardown1 := setupCouchbaseCollection(t, ctx, cluster, defaultBucketName, scopeName, collectionNameParam, paramTestParams)
	t.Cleanup(func() { teardown1(t) })

	authToolStmt, authTestParams := getCouchbaseAuthToolInfo(collectionNameAuth)
	teardown2 := setupCouchbaseCollection(t, ctx, cluster, defaultBucketName, scopeName, collectionNameAuth, authTestParams)
	t.Cleanup(func() { teardown2(t) })

	tmplSelectCombined, tmplSelectFilterCombined, tmplSelectAll, params3 := getCouchbaseTemplateParamToolInfo()
	teardown3 := setupCouchbaseCollection(t, ctx, cluster, defaultBucketName, scopeName, collectionNameTemplateParam, params3)
	t.Cleanup(func() { teardown3(t) })

	// Configure Toolbox
	toolsFile := tests.GetToolsConfig(sourceConfig, couchbaseToolType, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, authToolStmt)
	toolsFile = tests.AddTemplateParamConfig(t, toolsFile, couchbaseToolType, tmplSelectCombined, tmplSelectFilterCombined, tmplSelectAll)

	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile)
	if err != nil {
		t.Fatalf("command initialization failed: %s", err)
	}
	t.Cleanup(cleanup)

	// Wait for server
	waitCtx, waitCancel := context.WithTimeout(ctx, 20*time.Second)
	defer waitCancel()
	if _, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out); err != nil {
		t.Fatalf("toolbox didn't start: %s", err)
	}

	expected := tests.GetBaseMCPExpectedTools()
	expected = append(expected, tests.GetTemplateParamMCPExpectedTools()...)
	tests.RunMCPToolsListMethod(t, expected)
}

func TestCouchbaseMCPCallTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)

	// Start Couchbase Container
	cbContainer, err := tccouchbase.Run(ctx, "couchbase/server:7.2.0",
		tccouchbase.WithAdminCredentials(defaultUser, defaultPass),
		tccouchbase.WithBuckets(tccouchbase.NewBucket(defaultBucketName)),
	)
	if err != nil {
		t.Fatalf("failed to start couchbase container: %s", err)
	}
	t.Cleanup(func() {
		if err := cbContainer.Terminate(context.Background()); err != nil {
			t.Logf("failed to terminate container: %s", err)
		}
	})

	connectionString, err := cbContainer.ConnectionString(ctx)
	if err != nil {
		t.Fatalf("failed to get connection string: %s", err)
	}

	// Set up Clouchbase cluster
	cluster, err := initCouchbaseCluster(connectionString, defaultUser, defaultPass)
	if err != nil {
		t.Fatalf("unable to create Couchbase connection: %s", err)
	}
	t.Cleanup(func() {
		if err := cluster.Close(nil); err != nil {
			t.Errorf("failed to close Couchbase cluster: %v", err)
		}
	})

	sourceConfig := getCouchbaseVars(connectionString)
	scopeName := "_default"

	// Prepare Data
	collectionNameParam := "param_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	collectionNameAuth := "auth_" + strings.ReplaceAll(uuid.New().String(), "-", "")
	collectionNameTemplateParam := "template_param_" + strings.ReplaceAll(uuid.New().String(), "-", "")

	paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, paramTestParams := getCouchbaseParamToolInfo(collectionNameParam)
	teardown1 := setupCouchbaseCollection(t, ctx, cluster, defaultBucketName, scopeName, collectionNameParam, paramTestParams)
	t.Cleanup(func() { teardown1(t) })

	authToolStmt, authTestParams := getCouchbaseAuthToolInfo(collectionNameAuth)
	teardown2 := setupCouchbaseCollection(t, ctx, cluster, defaultBucketName, scopeName, collectionNameAuth, authTestParams)
	t.Cleanup(func() { teardown2(t) })

	tmplSelectCombined, tmplSelectFilterCombined, tmplSelectAll, params3 := getCouchbaseTemplateParamToolInfo()
	teardown3 := setupCouchbaseCollection(t, ctx, cluster, defaultBucketName, scopeName, collectionNameTemplateParam, params3)
	t.Cleanup(func() { teardown3(t) })

	// Configure Toolbox
	toolsFile := tests.GetToolsConfig(sourceConfig, couchbaseToolType, paramToolStmt, idParamToolStmt, nameParamToolStmt, arrayToolStmt, authToolStmt)
	toolsFile = tests.AddTemplateParamConfig(t, toolsFile, couchbaseToolType, tmplSelectCombined, tmplSelectFilterCombined, tmplSelectAll)

	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile)
	if err != nil {
		t.Fatalf("command initialization failed: %s", err)
	}
	t.Cleanup(cleanup)

	// Wait for server
	waitCtx, waitCancel := context.WithTimeout(ctx, 20*time.Second)
	defer waitCancel()
	if _, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out); err != nil {
		t.Fatalf("toolbox didn't start: %s", err)
	}

	select1Want := "[{\"$1\":1}]"
	mcpMyFailToolWant := `{"jsonrpc":"2.0","id":"invoke-fail-tool","result":{"content":[{"type":"text","text":"error processing request: unable to execute query: parsing failure | {\"statement\":\"SELEC 1;\"`
	mcpSelect1Want := `{"jsonrpc":"2.0","id":"invoke my-auth-required-tool","result":{"content":[{"type":"text","text":"{\"$1\":1}"}]}}`
	tmplSelectId1Want := "[{\"age\":21,\"id\":1,\"name\":\"Alex\"}]"
	selectAllWant := "[{\"age\":21,\"id\":1,\"name\":\"Alex\"},{\"age\":100,\"id\":2,\"name\":\"Alice\"}]"

	tests.RunToolInvokeTest(t, select1Want, tests.WithMCP())
	tests.RunMCPToolCallMethod(t, mcpMyFailToolWant, mcpSelect1Want)
	tests.RunToolInvokeWithTemplateParameters(t, collectionNameTemplateParam,
		tests.WithTmplSelectId1Want(tmplSelectId1Want),
		tests.WithSelectAllWant(selectAllWant),
		tests.DisableDdlTest(),
		tests.DisableInsertTest(),
		tests.WithMCPTemplate(),
	)
}
