// Copyright 2025 MongoDB Inc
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
//

package plugins

import (
	"testing"

	"github.com/stretchr/testify/assert"
	apiextensions "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/utils/ptr"

	configv1alpha1 "github.com/crd2go/openapi2crd/pkg/apis/config/v1alpha1"
)

func TestExtensionsProcessExactPaths(t *testing.T) {
	tests := []struct {
		name        string
		configPath  string
		path        []string
		wantApplied bool
	}{
		{name: "nested", configPath: "settings.name", path: []string{"$", "settings", "name"}, wantApplied: true},
		{name: "bare property", configPath: "name", path: []string{"$", "name"}, wantApplied: true},
		{name: "nested does not match bare", configPath: "settings.name", path: []string{"$", "name"}},
		{name: "sibling does not match", configPath: "settings.name", path: []string{"$", "settings", "other"}},
		{name: "dotted literal is one segment", configPath: "a.b", path: []string{"$", "a.b"}},
		{name: "root", configPath: "", path: []string{"$"}},
		{name: "array wildcard", configPath: "settings.*.name", path: []string{"$", "settings", "items", "name"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			property := &apiextensions.JSONSchemaProps{}
			request := &PropertyProcessorRequest{
				Property: property,
				PropertyConfig: &configv1alpha1.PropertyMapping{Extensions: []configv1alpha1.Extension{{
					Property:               test.configPath,
					XKubernetesValidations: apiextensionsv1.ValidationRules{{Rule: "self > 0"}},
				}}},
				Path: test.path,
			}

			assert.NoError(t, (&Extensions{}).Process(request))
			if test.wantApplied {
				assert.Equal(t, "self > 0", property.XValidations[0].Rule)
			} else {
				assert.Empty(t, property.XValidations)
			}
		})
	}
}

func TestExtensionsProcessAppendsAndPreservesRuleFields(t *testing.T) {
	rule := apiextensionsv1.ValidationRule{
		Rule:              "self > 0",
		Message:           "must be positive",
		MessageExpression: "'invalid: ' + string(self)",
		Reason:            ptr.To(apiextensionsv1.FieldValueForbidden),
		FieldPath:         ".value",
		OptionalOldSelf:   ptr.To(true),
	}
	property := &apiextensions.JSONSchemaProps{
		XValidations: apiextensions.ValidationRules{{Rule: "existing", Message: "keep me"}},
	}
	request := &PropertyProcessorRequest{
		Property: property,
		PropertyConfig: &configv1alpha1.PropertyMapping{Extensions: []configv1alpha1.Extension{{
			Property:               "settings.name",
			XKubernetesValidations: apiextensionsv1.ValidationRules{rule},
		}}},
		Path: []string{"$", "settings", "name"},
	}

	assert.NoError(t, (&Extensions{}).Process(request))
	assert.Equal(t, apiextensions.ValidationRules{
		{Rule: "existing", Message: "keep me"},
		{
			Rule:              rule.Rule,
			Message:           rule.Message,
			MessageExpression: rule.MessageExpression,
			Reason:            ptr.To(apiextensions.FieldValueForbidden),
			FieldPath:         rule.FieldPath,
			OptionalOldSelf:   ptr.To(true),
		},
	}, property.XValidations)
}

func TestExtensionsProcessNilAndEmptyNoOp(t *testing.T) {
	property := &apiextensions.JSONSchemaProps{}
	requests := []*PropertyProcessorRequest{
		nil,
		{Path: []string{"$", "name"}},
		{Property: property, Path: []string{"$", "name"}},
		{Property: property, PropertyConfig: &configv1alpha1.PropertyMapping{}, Path: []string{"$", "name"}},
		{
			Property:       property,
			PropertyConfig: &configv1alpha1.PropertyMapping{Extensions: []configv1alpha1.Extension{{Property: "name"}}},
			Path:           []string{"$", "name"},
		},
	}

	for _, request := range requests {
		assert.NoError(t, (&Extensions{}).Process(request))
	}
	assert.Empty(t, property.XValidations)
}
