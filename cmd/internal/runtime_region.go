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

package internal

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"cloud.google.com/go/compute/metadata"
)

// runtimeRegionTimeout is the maximum time to get the region from the metadata server.
const runtimeRegionTimeout = 5 * time.Second

// runtimeRegionFunc returns the region where Toolbox runs on Cloud Run or GKE,
// or "" when Toolbox runs somewhere else.
type runtimeRegionFunc func(ctx context.Context) (string, error)

// detectRuntimeRegion returns the region where Toolbox runs on Cloud Run or GKE.
// It returns "" when Toolbox runs somewhere else (for example, locally).
func detectRuntimeRegion(ctx context.Context) (string, error) {
	onCloudRun := os.Getenv("K_SERVICE") != "" || os.Getenv("CLOUD_RUN_JOB") != ""
	onKubernetes := os.Getenv("KUBERNETES_SERVICE_HOST") != ""
	if !onCloudRun && !onKubernetes {
		return "", nil
	}

	ctx, cancel := context.WithTimeout(ctx, runtimeRegionTimeout)
	defer cancel()

	if onCloudRun {
		// The value is "projects/<project-number>/regions/<region>".
		v, err := metadata.GetWithContext(ctx, "instance/region")
		if err != nil {
			return "", fmt.Errorf("failed to get the Cloud Run region from the metadata server: %w", err)
		}
		region := v[strings.LastIndex(v, "/")+1:]
		if region == "" {
			return "", fmt.Errorf("unexpected Cloud Run region %q from the metadata server", v)
		}
		return region, nil
	}

	// Kubernetes that is not on Google Cloud (for example, kind or EKS) is not GKE.
	if !metadata.OnGCE() {
		return "", nil
	}
	zone, err := metadata.ZoneWithContext(ctx)
	if err != nil {
		return "", fmt.Errorf("failed to get the GKE zone from the metadata server: %w", err)
	}
	return regionFromZone(zone)
}

// regionFromZone returns the region of a zone, for example "us-central1" for "us-central1-a".
func regionFromZone(zone string) (string, error) {
	i := strings.LastIndex(zone, "-")
	if i <= 0 || i == len(zone)-1 {
		return "", fmt.Errorf("unexpected zone %q from the metadata server", zone)
	}
	return zone[:i], nil
}
