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

package qdrantcommon

import (
	"fmt"
	"math"

	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

// ValidateVectorParameter checks that name is a string parameter with
// embeddedBy, or an array of floats that the agent fills with a vector.
func ValidateVectorParameter(ps parameters.Parameters, name string) error {
	for _, p := range ps {
		if p.GetName() != name {
			continue
		}
		if p.GetEmbeddedBy() != "" {
			return nil
		}
		if arr, ok := p.(*parameters.ArrayParameter); ok && arr.GetItems() != nil && arr.GetItems().GetType() == parameters.TypeFloat {
			return nil
		}
		return fmt.Errorf("vector parameter %q must set embeddedBy or be an array of floats", name)
	}
	return fmt.Errorf("vector parameter %q is not in parameters", name)
}

// CheckVector rejects elements that do not fit in a float32. Qdrant stores
// them as null and keeps the broken point.
func CheckVector(v any) error {
	values, _ := v.([]any)
	for i, x := range values {
		if f, ok := x.(float64); ok && math.Abs(f) > math.MaxFloat32 {
			return fmt.Errorf("vector element %d is outside the float32 range", i)
		}
	}
	return nil
}
