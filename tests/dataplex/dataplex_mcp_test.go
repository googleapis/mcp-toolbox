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

package dataplex

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
)

func TestDataplexMCPListTools(t *testing.T) {
	sourceConfig := getDataplexVars(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)

	cmd, cleanup, err := tests.StartCmd(ctx, getDataplexToolsConfig(sourceConfig))
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	t.Cleanup(cleanup)

	waitCtx, cancelWait := context.WithTimeout(ctx, 3*time.Minute)
	defer cancelWait()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	expectedTools := func() []tests.MCPToolManifest {
		createDataAssetSchema := map[string]any{
			"properties": map[string]any{
				"accessGroupConfigs": map[string]any{
					"additionalProperties": true,
					"description":          "Optional. Map of access group configurations to associate with the Data Asset. Each key represents the access group ID, and the value is a list of string IAM role names (e.g. {'test-group': ['roles/bigquery.dataViewer']}). To find the list of supported roles that can be granted on the resource, refer to the IAM Roles documentation or use the roles:queryGrantableRoles API method (https://cloud.google.com/iam/docs/reference/rest/v1/roles/queryGrantableRoles).",
					"type":                 "object",
				},
				"dataAssetId": map[string]any{
					"description": "The unique ID of the Data Asset to create.",
					"type":        "string",
				},
				"dataProductId": map[string]any{
					"description": "The unique ID of the parent Data Product.",
					"type":        "string",
				},
				"labels": map[string]any{
					"additionalProperties": map[string]any{
						"type": "string",
					},
					"description": "Optional. The labels associated with the Data Asset.",
					"type":        "object",
				},
				"locationId": map[string]any{
					"description": "The location ID (e.g. 'us', 'us-central1') where the parent Data Product is located.",
					"type":        "string",
				},
				"resourceUri": map[string]any{
					"description": "The URI of the physical resource associated with the Data Asset (e.g. '//bigquery.googleapis.com/projects/my-project/datasets/my-dataset/tables/my-table').",
					"type":        "string",
				},
			},
			"required": []any{"locationId", "dataProductId", "dataAssetId", "resourceUri"},
			"type":     "object",
		}

		createDataProductSchema := map[string]any{
			"properties": map[string]any{
				"accessGroups": map[string]any{
					"description": "Optional. List of access groups to associate with the Data Product.",
					"items": map[string]any{
						"additionalProperties": true,
						"description":          "Access Group details (id, displayName, description, googleGroup, serviceAccount)",
						"type":                 "object",
					},
					"type": "array",
				},
				"dataProductId": map[string]any{
					"description": "Optional. The unique ID of the Data Product to create. If not specified, the backend will auto-generate an ID.",
					"type":        "string",
				},
				"description": map[string]any{
					"description": "Optional. The description of the Data Product.",
					"type":        "string",
				},
				"displayName": map[string]any{
					"description": "The display name of the Data Product.",
					"type":        "string",
				},
				"locationId": map[string]any{
					"description": "The location ID (e.g. 'us', 'us-central1') where the Data Product should be created.",
					"type":        "string",
				},
				"ownerEmails": map[string]any{
					"description": "The list of owner emails for the Data Product.",
					"items": map[string]any{
						"description": "Owner email address",
						"type":        "string",
					},
					"type": "array",
				},
			},
			"required": []any{"locationId", "displayName", "ownerEmails"},
			"type":     "object",
		}

		getDataAssetSchema := map[string]any{
			"properties": map[string]any{
				"dataAssetId": map[string]any{
					"description": "The unique ID of the Data Asset.",
					"type":        "string",
				},
				"dataProductId": map[string]any{
					"description": "The unique ID of the parent Data Product.",
					"type":        "string",
				},
				"locationId": map[string]any{
					"description": "The location ID (e.g., 'us', 'us-central1') where the Data Product is located.",
					"type":        "string",
				},
			},
			"required": []any{"locationId", "dataProductId", "dataAssetId"},
			"type":     "object",
		}

		getDataProductSchema := map[string]any{
			"properties": map[string]any{
				"dataProductId": map[string]any{
					"description": "The unique ID of the Data Product.",
					"type":        "string",
				},
				"locationId": map[string]any{
					"description": "The location ID (e.g., 'us', 'us-central1') where the Data Product is located.",
					"type":        "string",
				},
			},
			"required": []any{"locationId", "dataProductId"},
			"type":     "object",
		}

		listDataAssetsSchema := map[string]any{
			"properties": map[string]any{
				"dataProductId": map[string]any{
					"description": "The unique ID of the parent Data Product.",
					"type":        "string",
				},
				"filter": map[string]any{
					"description": "Optional. Filter string to list data assets. Based on the AIP-160 proposal. Use '=' for exact, and ':' for contains matching. String literals must be enclosed within \"\". Matching across all fields at once is not yet supported.",
					"type":        "string",
				},
				"locationId": map[string]any{
					"description": "The location ID (e.g., 'us', 'us-central1') where the Data Product is located.",
					"type":        "string",
				},
				"orderBy": map[string]any{
					"description": "Optional. Specifies the ordering of results.",
					"type":        "string",
				},
				"pageSize": map[string]any{
					"default":     float64(10),
					"description": "Optional. Number of returned data assets in the page.",
					"type":        "integer",
				},
			},
			"required": []any{"locationId", "dataProductId"},
			"type":     "object",
		}

		listDataProductsSchema := map[string]any{
			"properties": map[string]any{
				"filter": map[string]any{
					"description": "Optional. Filter string to list data products. Based on the AIP-160 proposal. Use '=' for exact, and ':' for contains matching. String literals must be enclosed within \"\". Matching across all fields at once is not yet supported. E.g. \"display_name:\\\"my-product\\\"\"",
					"type":        "string",
				},
				"orderBy": map[string]any{
					"description": "Optional. Specifies the ordering of results.",
					"type":        "string",
				},
				"pageSize": map[string]any{
					"default":     float64(10),
					"description": "Optional. Number of returned data products in the page.",
					"type":        "integer",
				},
			},
			"required": []any{},
			"type":     "object",
		}

		lookupContextSchema := map[string]any{
			"properties": map[string]any{
				"resources": map[string]any{
					"description": "A list of up to 10 resource names. Resources may belong to different projects, but all must belong to the same location.",
					"items": map[string]any{
						"description": "Name of a resource in the following format: projects/{project_id_or_number}/locations/{location}/entryGroups/{group}/entries/{entry}. Example for a BigQuery table: 'projects/{project_id_or_number}/locations/{location}/entryGroups/@bigquery/entries/bigquery.googleapis.com/projects/{project_id}/datasets/{dataset_id}/tables/{table_id}'. This is the same value which is returned by the search_entries tool's response in the dataplexEntry.name field.",
						"type":        "string",
					},
					"type": "array",
				},
			},
			"required": []any{"resources"},
			"type":     "object",
		}

		lookupEntrySchema := map[string]any{
			"properties": map[string]any{
				"aspectTypes": map[string]any{
					"default":     []any{},
					"description": "Optional. Limits the aspects returned to the provided aspect types. It only works when used together with CUSTOM view.",
					"items": map[string]any{
						"description": "The types of aspects to be included in the response in the format `projects/{project}/locations/{location}/aspectTypes/{aspectType}`.",
						"type":        "string",
					},
					"type": "array",
				},
				"entry": map[string]any{
					"description": "Required. The resource name of the Entry in the following form: projects/{project}/locations/{location}/entryGroups/{entryGroup}/entries/{entry}.",
					"type":        "string",
				},
				"view": map[string]any{
					"default":     float64(2),
					"description": "\n\t\t\t\t## Argument: view\n\n\t\t\t\t**Type:** Integer\n\n\t\t\t\t**Description:** Optional. Specifies the parts of the entry and its aspects to return.\n\n\t\t\t\t**Possible Values:**\n\n\t\t\t\t*   1 (BASIC): Returns entry without aspects.\n\t\t\t\t*   2 (FULL): Return all required aspects and the keys of non-required aspects. (Default)\n\t\t\t\t*   3 (CUSTOM): Return the entry and aspects requested in aspect_types field (at most 100 aspects). Always use this view when aspect_types is not empty.\n\t\t\t\t*   4 (ALL): Return the entry and both required and optional aspects (at most 100 aspects)\n\t\t\t\t",
					"type":        "integer",
				},
			},
			"required": []any{"entry"},
			"type":     "object",
		}

		searchAspectTypesSchema := map[string]any{
			"properties": map[string]any{
				"orderBy": map[string]any{
					"default":     "relevance",
					"description": "Optional. Specifies the ordering of results. Supported values are: relevance, last_modified_timestamp, last_modified_timestamp asc",
					"type":        "string",
				},
				"pageSize": map[string]any{
					"default":     float64(5),
					"description": "Optional. Number of returned aspect types in the search page.",
					"type":        "integer",
				},
				"query": map[string]any{
					"description": "The query against which aspect type should be matched.",
					"type":        "string",
				},
			},
			"required": []any{"query"},
			"type":     "object",
		}

		searchDqScansSchema := map[string]any{
			"properties": map[string]any{
				"dataScanId": map[string]any{
					"default":     "",
					"description": "Optional. The resource name of the data scan to filter by: projects/{project}/locations/{locationId}/dataScans/{dataScanId}.",
					"type":        "string",
				},
				"filter": map[string]any{
					"default":     "",
					"description": "Optional. Filter string to search/filter data quality scans. E.g. \"display_name = \\\"my-scan\\\"\"",
					"type":        "string",
				},
				"orderBy": map[string]any{
					"default":     "",
					"description": "Specifies the ordering of results.",
					"type":        "string",
				},
				"pageSize": map[string]any{
					"default":     float64(10),
					"description": "Number of returned data quality scans in the page.",
					"type":        "integer",
				},
				"resourcePath": map[string]any{
					"default":     "",
					"description": "Optional. The resource path of the table or storage bucket to filter by. Maps to data.entity in the filter string. E.g. \"//bigquery.googleapis.com/projects/P/datasets/D/tables/T\"",
					"type":        "string",
				},
			},
			"required": []any{},
			"type":     "object",
		}

		searchEntriesSchema := map[string]any{
			"properties": map[string]any{
				"orderBy": map[string]any{
					"default":     "relevance",
					"description": "Optional. Specifies the ordering of results. Supported values are: relevance, last_modified_timestamp, last_modified_timestamp asc",
					"type":        "string",
				},
				"pageSize": map[string]any{
					"default":     float64(5),
					"description": "Optional. Number of results in the search page.",
					"type":        "integer",
				},
				"query": map[string]any{
					"description": "A query string for searching entries, following Dataplex search syntax. Supports logical operators (AND, OR, NOT) and grouping. For example, to find a table that might have been renamed, you could use 'type:table (name:books OR fiction)'. This can be more efficient than multiple separate calls.Warning: Performing broad searches without specific filters (e.g., type:table) can be slow and consume significant resources. When performing exploratory searches, always use the pageSize parameter to limit the number of results returned.",
					"type":        "string",
				},
				"scope": map[string]any{
					"default":     "",
					"description": "Optional. A scope limits the search space to a particular project or organization. It must be in the format: organizations/<org_id> or projects/<project_id> or projects/<project_number>.",
					"type":        "string",
				},
			},
			"required": []any{"query"},
			"type":     "object",
		}

		updateDataAssetSchema := map[string]any{
			"properties": map[string]any{
				"accessGroupConfigs": map[string]any{
					"additionalProperties": true,
					"description":          "Optional. Map of access group configurations to associate with the Data Asset. Each key represents the access group ID, and the value is a list of string IAM role names (e.g. {'test-group': ['roles/bigquery.dataViewer']}). To find the list of supported roles that can be granted on the resource, refer to the IAM Roles documentation or use the roles:queryGrantableRoles API method (https://cloud.google.com/iam/docs/reference/rest/v1/roles/queryGrantableRoles).",
					"type":                 "object",
				},
				"dataAssetId": map[string]any{
					"description": "The unique ID of the Data Asset to update.",
					"type":        "string",
				},
				"dataProductId": map[string]any{
					"description": "The unique ID of the parent Data Product.",
					"type":        "string",
				},
				"labels": map[string]any{
					"additionalProperties": map[string]any{
						"type": "string",
					},
					"description": "Optional. The labels associated with the Data Asset.",
					"type":        "object",
				},
				"locationId": map[string]any{
					"description": "The location ID (e.g. 'us', 'us-central1') where the parent Data Product is located.",
					"type":        "string",
				},
				"updateMask": map[string]any{
					"description": "Optional. The list of fields to update. If not specified, all non-empty fields will be updated.",
					"items": map[string]any{
						"description": "",
						"type":        "string",
					},
					"type": "array",
				},
			},
			"required": []any{"locationId", "dataProductId", "dataAssetId"},
			"type":     "object",
		}

		updateDataProductAspectsSchema := map[string]any{
			"properties": map[string]any{
				"aspects": map[string]any{
					"description": "The list of aspects to update on the Data Product Entry.",
					"items": map[string]any{
						"additionalProperties": true,
						"description":          "Aspect details containing: projectId (string, required, 'dataplex-types' for system aspects), locationId (string, required, 'global' for system aspects), aspectTypeId (string, required, e.g. 'overview' or 'refresh-cadence'), and data (object, required, the aspect payload details. For 'overview' (documentation), data accepts: content (string, required, markdown or text), contentType (string, optional, MARKDOWN or HTML), and links (array of objects with url and title). For 'refresh-cadence' (contract), data accepts: frequency (string, required: Daily, Weekly, Monthly, etc.), refreshTime (string, optional, e.g. '09:00 PST'), thresholdInMinutes (int, optional), and cronSchedule (string, optional)).",
						"type":                 "object",
					},
					"type": "array",
				},
				"dataProductId": map[string]any{
					"description": "The unique ID of the Data Product.",
					"type":        "string",
				},
				"locationId": map[string]any{
					"description": "The location ID (e.g. 'us', 'us-central1') of the Data Product.",
					"type":        "string",
				},
			},
			"required": []any{"locationId", "dataProductId", "aspects"},
			"type":     "object",
		}

		updateDataProductSchema := map[string]any{
			"properties": map[string]any{
				"accessGroups": map[string]any{
					"description": "Optional. List of access groups to associate with the Data Product.",
					"items": map[string]any{
						"additionalProperties": true,
						"description":          "Access Group details (id, displayName, description, googleGroup, serviceAccount)",
						"type":                 "object",
					},
					"type": "array",
				},
				"dataProductId": map[string]any{
					"description": "The data product ID.",
					"type":        "string",
				},
				"description": map[string]any{
					"description": "Optional. Description of the data product.",
					"type":        "string",
				},
				"displayName": map[string]any{
					"description": "Optional. Display name of the data product.",
					"type":        "string",
				},
				"locationId": map[string]any{
					"description": "The location to update the data product in.",
					"type":        "string",
				},
				"ownerEmails": map[string]any{
					"description": "Optional. The email addresses of the owners of the data product.",
					"items": map[string]any{
						"description": "Owner email address",
						"type":        "string",
					},
					"type": "array",
				},
				"updateMask": map[string]any{
					"description": "Optional. The fields to update. If not specified, all fields provided will be updated.",
					"items": map[string]any{
						"description": "Field path to update",
						"type":        "string",
					},
					"type": "array",
				},
			},
			"required": []any{"locationId", "dataProductId"},
			"type":     "object",
		}

		checkDataQualitySchema := map[string]any{
			"properties": map[string]any{
				"location": map[string]any{
					"description": "The Google Cloud region where the Dataplex scan should be created and executed (e.g., 'us-central1').",
					"type":        "string",
				},
				"publish": map[string]any{
					"description": "Whether to publish the generated quality scores/results to the Dataplex Universal Catalog.",
					"type":        "boolean",
				},
				"resourcePath": map[string]any{
					"description": "The BigQuery table or Cloud Storage path to check. For BigQuery: accepts raw table name (e.g. 'my_table'), dataset.table (e.g. 'my_dataset.my_table'), or fully-qualified path (e.g. '//bigquery.googleapis.com/projects/{project}/datasets/{dataset}/tables/{table}'). For Cloud Storage: accepts raw bucket name (e.g. 'my-bucket'), gs:// URI (e.g. 'gs://my-bucket'), or fully-qualified path (e.g. '//storage.googleapis.com/projects/{project}/buckets/{bucket}').",
					"type":        "string",
				},
				"specJSON": map[string]any{
					"description": "A JSON-serialized string of the Dataplex DataQualitySpec proto message containing the rules and optional configuration. Example format: {\"rules\": [{\"column\": \"my_col\", \"dimension\": \"COMPLETENESS\", \"nonNullExpectation\": {}}], \"catalogPublishingEnabled\": false}",
					"type":        "string",
				},
			},
			"required": []any{"resourcePath", "location", "specJSON", "publish"},
			"type":     "object",
		}

		discoverMetadataSchema := map[string]any{
			"properties": map[string]any{
				"location": map[string]any{
					"description": "The Google Cloud region where the Dataplex scan should be created and executed (e.g., 'us-central1'). This should match the location of the GCS bucket.",
					"type":        "string",
				},
				"resourcePath": map[string]any{
					"description": "The Cloud Storage bucket to discover. Accepts raw bucket name (e.g. 'my-bucket'), standard gs:// URI (e.g. 'gs://my-bucket'), or fully-qualified resource path (e.g. '//storage.googleapis.com/projects/{project}/buckets/{bucket}').",
					"type":        "string",
				},
			},
			"required": []any{"resourcePath", "location"},
			"type":     "object",
		}

		generateDataInsightsSchema := map[string]any{
			"properties": map[string]any{
				"location": map[string]any{
					"description": "The Google Cloud region where the Dataplex scan should be created and executed (e.g., 'us-central1'). This should match the location of the BigQuery resource or the published location of the asset in the catalog.",
					"type":        "string",
				},
				"publish": map[string]any{
					"default":     false,
					"description": "Optional. If true, automatically publishes the results to the Knowledge Catalog upon successful completion. False by default.",
					"type":        "boolean",
				},
				"resourcePath": map[string]any{
					"description": "The fully-qualified BigQuery resource path of the dataset or table to analyze. Format: //bigquery.googleapis.com/projects/{project}/datasets/{dataset} or //bigquery.googleapis.com/projects/{project}/datasets/{dataset}/tables/{table}.",
					"type":        "string",
				},
			},
			"required": []any{"resourcePath", "location"},
			"type":     "object",
		}

		generateDataProfileSchema := map[string]any{
			"properties": map[string]any{
				"location": map[string]any{
					"description": "The Google Cloud region where the Dataplex scan should be created and executed (e.g., 'us-central1'). This should match the location of the BigQuery resource.",
					"type":        "string",
				},
				"publish": map[string]any{
					"description": "Whether to publish the generated profile results to the Dataplex Universal Catalog.",
					"type":        "boolean",
				},
				"resourcePath": map[string]any{
					"description": "The BigQuery table to analyze. Accepts raw table name (e.g. 'my_table'), dataset.table (e.g. 'my_dataset.my_table'), or fully-qualified resource path (e.g. '//bigquery.googleapis.com/projects/{project}/datasets/{dataset}/tables/{table}').",
					"type":        "string",
				},
			},
			"required": []any{"resourcePath", "location", "publish"},
			"type":     "object",
		}

		getDataInsightsSchema := map[string]any{
			"properties": map[string]any{
				"location": map[string]any{
					"description": "The Google Cloud region where the Dataplex scan was created (e.g. 'us-central1').",
					"type":        "string",
				},
				"scanId": map[string]any{
					"description": "The unique ID of the Dataplex DataScan (e.g. 'nq-doc-12345...'). This is extracted from the target or name field of the creation operation.",
					"type":        "string",
				},
			},
			"required": []any{"scanId", "location"},
			"type":     "object",
		}

		getDataProfileSchema := map[string]any{
			"properties": map[string]any{
				"location": map[string]any{
					"description": "The Google Cloud region where the Dataplex scan was created (e.g. 'us-central1').",
					"type":        "string",
				},
				"scanId": map[string]any{
					"description": "The unique ID of the Dataplex DataScan (e.g. 'nq-prof-12345...'). This is extracted from the target or name field of the creation operation.",
					"type":        "string",
				},
			},
			"required": []any{"scanId", "location"},
			"type":     "object",
		}

		getDataQualityResultsSchema := map[string]any{
			"properties": map[string]any{
				"location": map[string]any{
					"description": "The Google Cloud region where the Dataplex scan was created (e.g. 'us-central1').",
					"type":        "string",
				},
				"scanId": map[string]any{
					"description": "The unique ID of the Dataplex DataScan (e.g. 'nq-dq-12345...'). This is extracted from the target or name field of the creation operation.",
					"type":        "string",
				},
			},
			"required": []any{"scanId", "location"},
			"type":     "object",
		}

		getDiscoveryResultsSchema := map[string]any{
			"properties": map[string]any{
				"location": map[string]any{
					"description": "The Google Cloud region where the Dataplex scan was created (e.g. 'us-central1').",
					"type":        "string",
				},
				"scanId": map[string]any{
					"description": "The unique ID of the Dataplex DataScan (e.g. 'nq-disc-12345...'). This is extracted from the target or name field of the creation operation.",
					"type":        "string",
				},
			},
			"required": []any{"scanId", "location"},
			"type":     "object",
		}

		getOperationSchema := map[string]any{
			"properties": map[string]any{
				"operationName": map[string]any{
					"description": "The fully-qualified resource name of the operation returned by generate_data_insights. Format: projects/{projectId}/locations/{locationId}/operations/{operationId}.",
					"type":        "string",
				},
			},
			"required": []any{"operationName"},
			"type":     "object",
		}

		getRunStatusSchema := map[string]any{
			"properties": map[string]any{
				"jobId": map[string]any{
					"description": "Optional. The specific unique ID of the background job run (DataScanJob) to track. If not provided, tracks the latest execution run.",
					"type":        "string",
				},
				"location": map[string]any{
					"description": "The Google Cloud region where the Dataplex scan was created (e.g. 'us-central1').",
					"type":        "string",
				},
				"scanId": map[string]any{
					"description": "The unique ID of the Dataplex DataScan (e.g. 'nq-doc-12345...').",
					"type":        "string",
				},
			},
			"required": []any{"scanId", "location"},
			"type":     "object",
		}

		return []tests.MCPToolManifest{
			{Name: "my-dataplex-create-data-asset-tool", Description: "Simple dataplex create data asset tool to test end to end functionality.", InputSchema: createDataAssetSchema},
			{Name: "my-auth-dataplex-create-data-asset-tool", Description: "Simple dataplex create data asset tool to test end to end functionality.", InputSchema: createDataAssetSchema},
			{Name: "my-dataplex-create-data-product-tool", Description: "Simple dataplex create data product tool to test end to end functionality.", InputSchema: createDataProductSchema},
			{Name: "my-auth-dataplex-create-data-product-tool", Description: "Simple dataplex create data product tool to test end to end functionality.", InputSchema: createDataProductSchema},
			{Name: "my-dataplex-get-data-asset-tool", Description: "Simple dataplex get data asset tool to test end to end functionality.", InputSchema: getDataAssetSchema},
			{Name: "my-auth-dataplex-get-data-asset-tool", Description: "Simple dataplex get data asset tool to test end to end functionality.", InputSchema: getDataAssetSchema},
			{Name: "my-dataplex-get-data-product-tool", Description: "Simple dataplex get data product tool to test end to end functionality.", InputSchema: getDataProductSchema},
			{Name: "my-auth-dataplex-get-data-product-tool", Description: "Simple dataplex get data product tool to test end to end functionality.", InputSchema: getDataProductSchema},
			{Name: "my-dataplex-list-data-assets-tool", Description: "Simple dataplex list data assets tool to test end to end functionality.", InputSchema: listDataAssetsSchema},
			{Name: "my-auth-dataplex-list-data-assets-tool", Description: "Simple dataplex list data assets tool to test end to end functionality.", InputSchema: listDataAssetsSchema},
			{Name: "my-dataplex-list-data-products-tool", Description: "Simple dataplex list data products tool to test end to end functionality.", InputSchema: listDataProductsSchema},
			{Name: "my-auth-dataplex-list-data-products-tool", Description: "Simple dataplex list data products tool to test end to end functionality.", InputSchema: listDataProductsSchema},
			{Name: "my-dataplex-lookup-context-tool", Description: "Simple dataplex lookup context tool to test end to end functionality.", InputSchema: lookupContextSchema},
			{Name: "my-auth-dataplex-lookup-context-tool", Description: "Simple dataplex lookup context tool to test end to end functionality.", InputSchema: lookupContextSchema},
			{Name: "my-dataplex-lookup-entry-tool", Description: "Simple dataplex lookup entry tool to test end to end functionality.", InputSchema: lookupEntrySchema},
			{Name: "my-auth-dataplex-lookup-entry-tool", Description: "Simple dataplex lookup entry tool to test end to end functionality.", InputSchema: lookupEntrySchema},
			{Name: "my-dataplex-search-aspect-types-tool", Description: "Simple dataplex search aspect types tool to test end to end functionality.", InputSchema: searchAspectTypesSchema},
			{Name: "my-auth-dataplex-search-aspect-types-tool", Description: "Simple dataplex search aspect types tool to test end to end functionality.", InputSchema: searchAspectTypesSchema},
			{Name: "my-dataplex-search-dq-scans-tool", Description: "Simple dataplex search dq scans tool to test end to end functionality.", InputSchema: searchDqScansSchema},
			{Name: "my-auth-dataplex-search-dq-scans-tool", Description: "Simple dataplex search dq scans tool to test end to end functionality.", InputSchema: searchDqScansSchema},
			{Name: "my-dataplex-search-entries-tool", Description: "Simple dataplex search entries tool to test end to end functionality.", InputSchema: searchEntriesSchema},
			{Name: "my-auth-dataplex-search-entries-tool", Description: "Simple dataplex search entries tool to test end to end functionality.", InputSchema: searchEntriesSchema},
			{Name: "my-dataplex-update-data-asset-tool", Description: "Simple dataplex update data asset tool to test end to end functionality.", InputSchema: updateDataAssetSchema},
			{Name: "my-auth-dataplex-update-data-asset-tool", Description: "Simple dataplex update data asset tool to test end to end functionality.", InputSchema: updateDataAssetSchema},
			{Name: "my-dataplex-update-data-product-aspects-tool", Description: "Simple dataplex update data product aspects tool to test end to end functionality.", InputSchema: updateDataProductAspectsSchema},
			{Name: "my-auth-dataplex-update-data-product-aspects-tool", Description: "Simple dataplex update data product aspects tool to test end to end functionality.", InputSchema: updateDataProductAspectsSchema},
			{Name: "my-dataplex-update-data-product-tool", Description: "Simple dataplex update data product tool to test end to end functionality.", InputSchema: updateDataProductSchema},
			{Name: "my-auth-dataplex-update-data-product-tool", Description: "Simple dataplex update data product tool to test end to end functionality.", InputSchema: updateDataProductSchema},
			{Name: "my-dataplex-check-data-quality-tool", Description: "Simple dataplex check data quality tool to test end to end functionality.", InputSchema: checkDataQualitySchema},
			{Name: "my-dataplex-discover-metadata-tool", Description: "Simple dataplex discover metadata tool to test end to end functionality.", InputSchema: discoverMetadataSchema},
			{Name: "my-dataplex-generate-data-insights-tool", Description: "Simple dataplex generate data insights tool to test end to end functionality.", InputSchema: generateDataInsightsSchema},
			{Name: "my-dataplex-generate-data-profile-tool", Description: "Simple dataplex generate data profile tool to test end to end functionality.", InputSchema: generateDataProfileSchema},
			{Name: "my-dataplex-get-data-insights-tool", Description: "Simple dataplex get data insights tool to test end to end functionality.", InputSchema: getDataInsightsSchema},
			{Name: "my-dataplex-get-data-profile-tool", Description: "Simple dataplex get data profile tool to test end to end functionality.", InputSchema: getDataProfileSchema},
			{Name: "my-dataplex-get-data-quality-results-tool", Description: "Simple dataplex get data quality results tool to test end to end functionality.", InputSchema: getDataQualityResultsSchema},
			{Name: "my-dataplex-get-discovery-results-tool", Description: "Simple dataplex get discovery results tool to test end to end functionality.", InputSchema: getDiscoveryResultsSchema},
			{Name: "my-dataplex-get-operation-tool", Description: "Simple dataplex get operation tool to test end to end functionality.", InputSchema: getOperationSchema},
			{Name: "my-dataplex-get-run-status-tool", Description: "Simple dataplex get run status tool to test end to end functionality.", InputSchema: getRunStatusSchema},
		}
	}()

	t.Run("verify tools/list registry returns complete manifest", func(t *testing.T) {
		tests.RunMCPToolsListMethod(t, expectedTools)
	})
}

func TestDataplexMCPCallTools(t *testing.T) {
	runDataplexToolEndpointsTest(t, withDataplexMCP())
}
