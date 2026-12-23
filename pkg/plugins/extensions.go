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
	"fmt"
	"reflect"
	"strings"

	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"

	configv1alpha1 "github.com/crd2go/openapi2crd/pkg/apis/config/v1alpha1"
	"k8s.io/apiextensions-api/pkg/apis/apiextensions/v1"
)

// Extensions adds configured CEL validations to matching CRD schema properties.
type Extensions struct{}

func (e *Extensions) Name() string {
	return "extensions"
}

func (e *Extensions) Process(req *PropertyProcessorRequest) error {
	if req == nil || req.Property == nil || req.PropertyConfig == nil || req.InSchemaFragment {
		return nil
	}

	// Only x-kubernetes-validations is supported; this is not a generic x-* passthrough.
	for _, extension := range req.PropertyConfig.Extensions {
		if len(extension.XKubernetesValidations) == 0 || !extensionPathMatches(extension.Property, req.Path) {
			continue
		}

		rules, err := convertExtensionValidationRules(extension.XKubernetesValidations)
		if err != nil {
			return fmt.Errorf("convert extension validation rules for property %q: %w", extension.Property, err)
		}
		req.Property.XValidations = append(req.Property.XValidations, rules...)
	}

	return nil
}

func (e *Extensions) ValidateMapping(req *MappingProcessorRequest) error {
	if req == nil || req.MappingConfig == nil {
		return nil
	}

	mapping := req.MappingConfig
	if err := validateConfiguredExtensions(req.CRD, "entry", &mapping.EntryMapping, []string{"spec", mapping.MajorVersion, "entry"}); err != nil {
		return err
	}
	if err := validateConfiguredExtensions(req.CRD, "status", &mapping.StatusMapping, []string{"status", mapping.MajorVersion}); err != nil {
		return err
	}
	return validateConfiguredExtensions(req.CRD, "parameters", &mapping.ParametersMapping, []string{"spec", mapping.MajorVersion})
}

func extensionPathMatches(configPath string, path []string) bool {
	if len(path) < 2 || path[0] != "$" {
		return false
	}

	segments, err := parseExtensionPath(configPath)
	if err != nil {
		return false
	}
	if len(segments) != len(path)-1 {
		return false
	}
	for i, segment := range segments {
		if segment != path[i+1] {
			return false
		}
	}
	return true
}

func parseExtensionPath(property string) ([]string, error) {
	if property == "" {
		return nil, fmt.Errorf("path must be a non-empty bare dotted relative path")
	}
	segments := strings.Split(property, ".")
	for _, segment := range segments {
		if segment == "" || strings.ContainsAny(segment, "*[]") || strings.HasPrefix(segment, "$") {
			return nil, fmt.Errorf("path must contain only plain named relative segments")
		}
	}
	return segments, nil
}

func validateConfiguredExtensions(
	crd *apiextensions.CustomResourceDefinition,
	section string,
	propertyConfig *configv1alpha1.PropertyMapping,
	targetPath []string,
) error {
	var schema *apiextensions.JSONSchemaProps
	if crd != nil && crd.Spec.Validation != nil {
		schema = crd.Spec.Validation.OpenAPIV3Schema
	}

	for _, extension := range propertyConfig.Extensions {
		if len(extension.XKubernetesValidations) == 0 {
			continue
		}

		segments, err := parseExtensionPath(extension.Property)
		if err != nil {
			return fmt.Errorf("%s mapping property %q: invalid extension path: %w", section, extension.Property, err)
		}
		rules, err := convertExtensionValidationRules(extension.XKubernetesValidations)
		if err != nil {
			return fmt.Errorf("%s mapping property %q: convert validation rules: %w", section, extension.Property, err)
		}

		fullPath := make([]string, 0, len(targetPath)+len(segments))
		fullPath = append(fullPath, targetPath...)
		fullPath = append(fullPath, segments...)
		property := findSchemaProperty(schema, fullPath)
		if property == nil {
			return fmt.Errorf("%s mapping property %q: final CRD schema property is absent", section, extension.Property)
		}

		matched := make([]bool, len(property.XValidations))
		for _, configuredRule := range rules {
			found := false
			for i, generatedRule := range property.XValidations {
				if !matched[i] && reflect.DeepEqual(configuredRule, generatedRule) {
					matched[i] = true
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("%s mapping property %q: configured validation rule %q is absent from final CRD schema", section, extension.Property, configuredRule.Rule)
			}
		}
	}
	return nil
}

func findSchemaProperty(schema *apiextensions.JSONSchemaProps, path []string) *apiextensions.JSONSchemaProps {
	for _, segment := range path {
		if schema == nil {
			return nil
		}
		child, ok := schema.Properties[segment]
		if !ok {
			return nil
		}
		schema = &child
	}
	return schema
}

func convertExtensionValidationRules(rules v1.ValidationRules) (apiextensions.ValidationRules, error) {
	converted := make(apiextensions.ValidationRules, len(rules))
	for i := range rules {
		if err := apiextensionsv1.Convert_v1_ValidationRule_To_apiextensions_ValidationRule(&rules[i], &converted[i], nil); err != nil {
			return nil, err
		}
	}
	return converted, nil
}
