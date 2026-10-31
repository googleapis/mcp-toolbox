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

package cloudhealthcare

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

// startHealthcareMCPServer starts a Toolbox server serving the given config
// over the MCP endpoint. Teardown is registered with t.Cleanup so the server
// stops and releases port 5000 even if startup fails.
func startHealthcareMCPServer(t *testing.T, ctx context.Context, config map[string]any) {
	t.Helper()

	cmd, cleanup, err := tests.StartCmd(ctx, config)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	t.Cleanup(cleanup)

	waitCtx, cancelWait := context.WithTimeout(ctx, 10*time.Second)
	defer cancelWait()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: %s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}
}

func dicomSearchBaseProperties(accessionDesc string) map[string]any {
	return map[string]any{
		"StudyInstanceUID":       map[string]any{"type": "string", "description": "The UID of the DICOM study", "default": ""},
		"PatientName":            map[string]any{"type": "string", "description": "The name of the patient", "default": ""},
		"PatientID":              map[string]any{"type": "string", "description": "The ID of the patient", "default": ""},
		"AccessionNumber":        map[string]any{"type": "string", "description": accessionDesc, "default": ""},
		"ReferringPhysicianName": map[string]any{"type": "string", "description": "The name of the referring physician", "default": ""},
		"StudyDate":              map[string]any{"type": "string", "description": "The date of the study in the format `YYYYMMDD`. You can also specify a date range in the format `YYYYMMDD-YYYYMMDD`", "default": ""},
		"fuzzymatching":          map[string]any{"type": "boolean", "description": `Whether to enable fuzzy matching for patient names. Fuzzy matching will perform tokenization and normalization of both the value of PatientName in the query and the stored value. It will match if any search token is a prefix of any stored token. For example, if PatientName is "John^Doe", then "jo", "Do" and "John Doe" will all match. However "ohn" will not match`, "default": false},
		"includefield": map[string]any{
			"type":        "array",
			"description": `List of attributeIDs, such as DICOM tag IDs or keywords. Set to ["all"] to return all available tags.`,
			"items":       map[string]any{"type": "string", "description": "The attributeID to include. Set to 'all' to return all available tags"},
			"default":     []any{},
		},
		"storeID": map[string]any{"type": "string", "description": "The DICOM store ID to get details for."},
	}
}

// getHealthcareMCPExpectedTools returns the full tools/list manifest expected
// for getToolsConfig + addClientAuthSourceConfig (15 tool types x 3 variants:
// default, client-auth, and auth-required).
func getHealthcareMCPExpectedTools() []tests.MCPToolManifest {
	emptySchema := map[string]any{
		"type":       "object",
		"properties": map[string]any{},
		"required":   []any{},
	}
	storeSchema := func(desc string) map[string]any {
		return map[string]any{
			"type": "object",
			"properties": map[string]any{
				"storeID": map[string]any{"type": "string", "description": desc},
			},
			"required": []any{"storeID"},
		}
	}

	seriesProps := dicomSearchBaseProperties("The accession number of the series")
	seriesProps["SeriesInstanceUID"] = map[string]any{"type": "string", "description": "The UID of the DICOM series", "default": ""}
	seriesProps["Modality"] = map[string]any{"type": "string", "description": "The modality of the series", "default": ""}

	instancesProps := dicomSearchBaseProperties("The accession number of the series")
	instancesProps["SeriesInstanceUID"] = map[string]any{"type": "string", "description": "The UID of the DICOM series", "default": ""}
	instancesProps["Modality"] = map[string]any{"type": "string", "description": "The modality of the series", "default": ""}
	instancesProps["SOPInstanceUID"] = map[string]any{"type": "string", "description": "The UID of the SOP instance.", "default": ""}

	specs := []struct {
		suffix   string
		desc     string
		authDesc string // if empty, defaults to desc
		schema   map[string]any
	}{
		{
			suffix:   "get-dataset-tool",
			desc:     "Tool to get a healthcare dataset",
			authDesc: "Tool to get a healthcare dataset with auth",
			schema:   emptySchema,
		},
		{
			suffix:   "list-fhir-stores-tool",
			desc:     "Tool to list FHIR stores",
			authDesc: "Tool to list FHIR stores with auth",
			schema:   emptySchema,
		},
		{
			suffix:   "list-dicom-stores-tool",
			desc:     "Tool to list DICOM stores",
			authDesc: "Tool to list DICOM stores with auth",
			schema:   emptySchema,
		},
		{
			suffix: "get-fhir-store-tool",
			desc:   "Tool to get a FHIR store",
			schema: storeSchema("The FHIR store ID to get details for."),
		},
		{
			suffix: "get-fhir-store-metrics-tool",
			desc:   "Tool to get FHIR store metrics",
			schema: storeSchema("The FHIR store ID to get metrics for."),
		},
		{
			suffix: "get-fhir-resource-tool",
			desc:   "Tool to get FHIR resource",
			schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"resourceType": map[string]any{"type": "string", "description": "The FHIR resource type to retrieve (e.g., Patient, Observation)."},
					"resourceID":   map[string]any{"type": "string", "description": "The ID of the FHIR resource to retrieve."},
					"storeID":      map[string]any{"type": "string", "description": "The FHIR store ID to retrieve the resource from."},
				},
				"required": []any{"resourceType", "resourceID", "storeID"},
			},
		},
		{
			suffix: "fhir-patient-search-tool",
			desc:   "Tool to search for patients",
			schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"active":           map[string]any{"type": "string", "description": "Whether the patient record is active. Use true or false", "default": ""},
					"city":             map[string]any{"type": "string", "description": "The city of the patient's address", "default": ""},
					"country":          map[string]any{"type": "string", "description": "The country of the patient's address", "default": ""},
					"postalcode":       map[string]any{"type": "string", "description": "The postal code of the patient's address", "default": ""},
					"state":            map[string]any{"type": "string", "description": "The state of the patient's address", "default": ""},
					"addressSubstring": map[string]any{"type": "string", "description": "A substring to search for in any address field", "default": ""},
					"birthDateRange":   map[string]any{"type": "string", "description": "A date range for the patient's birthdate in the format YYYY-MM-DD/YYYY-MM-DD. Omit the first or second date to indicate open-ended ranges (e.g. '/2000-01-01' or '1950-01-01/')", "default": ""},
					"deathDateRange":   map[string]any{"type": "string", "description": "A date range for the patient's death date in the format YYYY-MM-DD/YYYY-MM-DD. Omit the first or second date to indicate open-ended ranges (e.g. '/2000-01-01' or '1950-01-01/')", "default": ""},
					"deceased":         map[string]any{"type": "string", "description": "Whether the patient is deceased. Use true or false", "default": ""},
					"email":            map[string]any{"type": "string", "description": "The patient's email address", "default": ""},
					"gender":           map[string]any{"type": "string", "description": "The patient's gender. Must be one of 'male', 'female', 'other', or 'unknown'", "default": ""},
					"addressUse":       map[string]any{"type": "string", "description": "The use of the patient's address. Must be one of 'home', 'work', 'temp', 'old', or 'billing'", "default": ""},
					"name":             map[string]any{"type": "string", "description": "The patient's name. Can be a family name, given name, or both", "default": ""},
					"givenName":        map[string]any{"type": "string", "description": "A portion of the given name of the patient", "default": ""},
					"familyName":       map[string]any{"type": "string", "description": "A portion of the family name of the patient", "default": ""},
					"phone":            map[string]any{"type": "string", "description": "The patient's phone number", "default": ""},
					"language":         map[string]any{"type": "string", "description": "The patient's preferred language. Must be a valid BCP-47 code (e.g. 'en-US', 'es')", "default": ""},
					"identifier":       map[string]any{"type": "string", "description": "An identifier for the patient", "default": ""},
					"summary":          map[string]any{"type": "boolean", "description": "Requests the server to return a subset of the resource. Return a limited subset of elements from the resource. Enabled by default to reduce response size. Use get-fhir-resource tool to get full resource details (preferred) or set to false to disable.", "default": true},
					"storeID":          map[string]any{"type": "string", "description": "The FHIR store ID to retrieve the resource from."},
				},
				"required": []any{"storeID"},
			},
		},
		{
			suffix: "fhir-patient-everything-tool",
			desc:   "Tool for patient everything",
			schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"patientID": map[string]any{"type": "string", "description": "The ID of the patient FHIR resource for which the information is required"},
					"resourceTypesFilter": map[string]any{
						"type":        "array",
						"description": "List of FHIR resource types. If provided, only resources of the specified resource type(s) are returned.",
						"items":       map[string]any{"type": "string", "description": "A FHIR resource type"},
						"default":     []any{},
					},
					"sinceFilter": map[string]any{"type": "string", "description": "If provided, only resources updated after this time are returned. The time uses the format YYYY-MM-DDThh:mm:ss.sss+zz:zz. The time must be specified to the second and include a time zone. For example, 2015-02-07T13:28:17.239+02:00 or 2017-01-01T00:00:00Z", "default": ""},
					"storeID":     map[string]any{"type": "string", "description": "The FHIR store ID to retrieve the resource from."},
				},
				"required": []any{"patientID", "storeID"},
			},
		},
		{
			suffix: "fhir-fetch-page-tool",
			desc:   "Tool to fetch a page of FHIR resources",
			schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"pageURL": map[string]any{"type": "string", "description": "The full URL of the FHIR page to fetch. This would be the value of `Bundle.entry.link.url` field within the response returned from FHIR search or FHIR patient everything operations."},
				},
				"required": []any{"pageURL"},
			},
		},
		{
			suffix: "get-dicom-store-tool",
			desc:   "Tool to get a DICOM store",
			schema: storeSchema("The DICOM store ID to get details for."),
		},
		{
			suffix: "get-dicom-store-metrics-tool",
			desc:   "Tool to get DICOM store metrics",
			schema: storeSchema("The DICOM store ID to get metrics for."),
		},
		{
			suffix: "search-dicom-studies-tool",
			desc:   "Tool to search DICOM studies",
			schema: map[string]any{
				"type":       "object",
				"properties": dicomSearchBaseProperties("The accession number of the study"),
				"required":   []any{"storeID"},
			},
		},
		{
			suffix: "search-dicom-series-tool",
			desc:   "Tool to search DICOM series",
			schema: map[string]any{
				"type":       "object",
				"properties": seriesProps,
				"required":   []any{"storeID"},
			},
		},
		{
			suffix: "search-dicom-instances-tool",
			desc:   "Tool to search DICOM instances",
			schema: map[string]any{
				"type":       "object",
				"properties": instancesProps,
				"required":   []any{"storeID"},
			},
		},
		{
			suffix: "retrieve-rendered-dicom-instance-tool",
			desc:   "Tool to retrieve rendered DICOM instance",
			schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"StudyInstanceUID":  map[string]any{"type": "string", "description": "The UID of the DICOM study"},
					"SeriesInstanceUID": map[string]any{"type": "string", "description": "The UID of the DICOM series"},
					"SOPInstanceUID":    map[string]any{"type": "string", "description": "The UID of the SOP instance."},
					"FrameNumber":       map[string]any{"type": "integer", "description": "The frame number to retrieve (1-based). Only applicable to multi-frame instances.", "default": float64(1)},
					"storeID":           map[string]any{"type": "string", "description": "The DICOM store ID to get details for."},
				},
				"required": []any{"StudyInstanceUID", "SeriesInstanceUID", "SOPInstanceUID", "storeID"},
			},
		},
	}

	expected := make([]tests.MCPToolManifest, 0, len(specs)*3)
	for _, spec := range specs {
		authDesc := spec.authDesc
		if authDesc == "" {
			authDesc = spec.desc
		}
		expected = append(expected,
			tests.MCPToolManifest{
				Name:        "my-" + spec.suffix,
				Description: spec.desc,
				InputSchema: spec.schema,
			},
			tests.MCPToolManifest{
				Name:        "my-client-auth-" + spec.suffix,
				Description: spec.desc,
				InputSchema: spec.schema,
			},
			tests.MCPToolManifest{
				Name:        "my-auth-" + spec.suffix,
				Description: authDesc,
				InputSchema: spec.schema,
			},
		)
	}
	return expected
}

func TestHealthcareMCPListTools(t *testing.T) {
	sourceConfig := getHealthcareVars(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)

	toolsFile := getToolsConfig(sourceConfig)
	toolsFile = addClientAuthSourceConfig(t, toolsFile)

	startHealthcareMCPServer(t, ctx, toolsFile)

	t.Run("verify tools/list registry returns complete manifest", func(t *testing.T) {
		tests.RunMCPToolsListMethod(t, getHealthcareMCPExpectedTools())
	})
}

func TestHealthcareMCPCallTool(t *testing.T) {
	// Validate required env vars and create a shared client from an uncanceled
	// context so t.Cleanup store deletions succeed even if a subtest times out.
	getHealthcareVars(t)
	healthcareService, err := newHealthcareService(context.Background())
	if err != nil {
		t.Fatalf("failed to create healthcare service: %v", err)
	}

	// Each subtest owns its own Toolbox server lifecycle via t.Cleanup so port
	// 5000 is released before the store-restriction subtest starts its server.
	t.Run("default tools", func(t *testing.T) {
		sourceConfig := getHealthcareVars(t)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		t.Cleanup(cancel)

		fhirStoreID := "fhir-store-" + uuid.New().String()
		dicomStoreID := "dicom-store-" + uuid.New().String()

		patient1ID, patient2ID := setupHealthcareResources(t, healthcareService, healthcareDataset, fhirStoreID, dicomStoreID)

		toolsFile := getToolsConfig(sourceConfig)
		toolsFile = addClientAuthSourceConfig(t, toolsFile)

		startHealthcareMCPServer(t, ctx, toolsFile)

		datasetWant := fmt.Sprintf(`"name":"projects/%s/locations/%s/datasets/%s"`, healthcareProject, healthcareRegion, healthcareDataset)
		fhirStoreWant := fmt.Sprintf(`"name":"projects/%s/locations/%s/datasets/%s/fhirStores/%s"`, healthcareProject, healthcareRegion, healthcareDataset, fhirStoreID)
		dicomStoreWant := fmt.Sprintf(`"name":"projects/%s/locations/%s/datasets/%s/dicomStores/%s"`, healthcareProject, healthcareRegion, healthcareDataset, dicomStoreID)

		// Every helper below runs the same cases it runs over /api in the legacy
		// test, with the endpoint switched by withMCPExec().
		runGetDatasetToolInvokeTest(t, datasetWant, withMCPExec())
		runListFHIRStoresToolInvokeTest(t, fhirStoreWant, withMCPExec())
		runListDICOMStoresToolInvokeTest(t, withMCPExec())
		runGetFHIRStoreToolInvokeTest(t, fhirStoreID, fhirStoreWant, withMCPExec())
		runGetFHIRStoreMetricsToolInvokeTest(t, fhirStoreID, `"metrics"`, withMCPExec())
		runGetFHIRResourceToolInvokeTest(t, fhirStoreID, "Patient", patient1ID, `"id":"`+patient1ID+`"`, withMCPExec())
		runFHIRPatientSearchToolInvokeTest(t, fhirStoreID, []string{patient1ID, patient2ID}, withMCPExec())
		runFHIRPatientEverythingToolInvokeTest(t, fhirStoreID, patient1ID, `"resourceType":"Bundle"`, withMCPExec())

		nextURL := getNextPageURLForPatientEverything(t, fhirStoreID, patient2ID, withMCPExec())
		runFHIRFetchPageToolInvokeTest(t, nextURL, `"total":1`, withMCPExec())

		runGetDICOMStoreToolInvokeTest(t, dicomStoreID, dicomStoreWant, withMCPExec())
		runGetDICOMStoreMetricsToolInvokeTest(t, dicomStoreID, dicomStoreWant, withMCPExec())
		runSearchDICOMStudiesToolInvokeTest(t, dicomStoreID, withMCPExec())
		runSearchDICOMSeriesToolInvokeTest(t, dicomStoreID, withMCPExec())
		runSearchDICOMInstancesToolInvokeTest(t, dicomStoreID, withMCPExec())
		runRetrieveRenderedDICOMInstanceToolInvokeTest(t, dicomStoreID, withMCPExec())
	})

	t.Run("store restriction", func(t *testing.T) {
		sourceConfig := getHealthcareVars(t)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		t.Cleanup(cancel)

		allowedFHIRStoreID := "fhir-store-allowed-" + uuid.New().String()
		allowedDICOMStoreID := "dicom-store-allowed-" + uuid.New().String()
		disallowedFHIRStoreID := "fhir-store-disallowed-" + uuid.New().String()
		disallowedDICOMStoreID := "dicom-store-disallowed-" + uuid.New().String()

		setupHealthcareStoresOnly(t, healthcareService, healthcareDataset, allowedFHIRStoreID, allowedDICOMStoreID)
		setupHealthcareStoresOnly(t, healthcareService, healthcareDataset, disallowedFHIRStoreID, disallowedDICOMStoreID)

		sourceConfig["allowedFhirStores"] = []string{allowedFHIRStoreID}
		sourceConfig["allowedDicomStores"] = []string{allowedDICOMStoreID}

		config := map[string]any{
			"sources": map[string]any{
				"my-instance": sourceConfig,
			},
			"tools": map[string]any{
				"list-fhir-stores-restricted": map[string]any{
					"type":        "cloud-healthcare-list-fhir-stores",
					"source":      "my-instance",
					"description": "Tool to list fhir stores",
				},
				"list-dicom-stores-restricted": map[string]any{
					"type":        "cloud-healthcare-list-dicom-stores",
					"source":      "my-instance",
					"description": "Tool to list dicom stores",
				},
			},
		}

		startHealthcareMCPServer(t, ctx, config)

		runListFHIRStoresWithRestriction(t, allowedFHIRStoreID, disallowedFHIRStoreID, withMCPExec())
		runListDICOMStoresWithRestriction(t, allowedDICOMStoreID, disallowedDICOMStoreID, withMCPExec())
	})
}

type chcExecConfig struct {
	isMCP bool
}

type chcExecOption func(*chcExecConfig)

func withMCPExec() chcExecOption {
	return func(c *chcExecConfig) {
		c.isMCP = true
	}
}

func resolveExecConfig(opts ...chcExecOption) *chcExecConfig {
	config := &chcExecConfig{}
	for _, opt := range opts {
		opt(config)
	}
	return config
}

func getMCPResultJSON(t *testing.T, resp *tests.MCPCallToolResponse) string {
	t.Helper()
	if resp == nil || len(resp.Result.Content) == 0 {
		return "[]"
	}
	rows := make([]any, 0, len(resp.Result.Content))
	for _, block := range resp.Result.Content {
		if block.Type != "text" {
			continue
		}
		var obj any
		if err := json.Unmarshal([]byte(block.Text), &obj); err == nil {
			if slice, ok := obj.([]any); ok {
				rows = append(rows, slice...)
			} else {
				rows = append(rows, obj)
			}
		} else {
			rows = append(rows, block.Text)
		}
	}
	if len(rows) == 0 {
		return "[]"
	}
	b, err := json.Marshal(rows)
	if err != nil {
		t.Fatalf("error marshalling mcp result: %v", err)
	}
	return string(b)
}
