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

package cmd

import (
	"context"
	"strings"
	"testing"

	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apiextensions "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/cel"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/yaml"
)

func TestRunOpenapi2crd(t *testing.T) {
	tests := map[string]struct {
		input     string
		output    string
		overwrite bool
		split     bool
	}{
		"generates CRD successfully": {
			input:     "./testdata/config.yaml",
			output:    "./testdata/output.yaml",
			overwrite: true,
		},
		"generates CRD split into individual files": {
			input:     "./testdata/config.yaml",
			output:    "./testdata/split_output",
			overwrite: true,
			split:     true,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			fs := afero.NewMemMapFs()
			_, err := fs.Create(tt.input)
			require.NoError(t, err)
			err = afero.WriteFile(fs, tt.input, []byte(configFile()), 0o644)
			require.NoError(t, err)
			err = afero.WriteFile(fs, "./testdata/openapi.yaml", []byte(openapiFile()), 0o644)
			require.NoError(t, err)

			c := &RunnerConfig{
				Input:     tt.input,
				Output:    tt.output,
				Overwrite: tt.overwrite,
				MultiFile: tt.split,
			}

			err = runOpenapi2crd(context.Background(), fs, c)
			require.NoError(t, err)

			if tt.split {
				expectedFile := tt.output + "/examples.example.generated.mongodb.com.yaml"
				data, readErr := afero.ReadFile(fs, expectedFile)
				require.NoError(t, readErr)
				require.NotEmpty(t, data)
			}
		})
	}
}

func TestRunOpenapi2crdCELValidation(t *testing.T) {
	fs := afero.NewMemMapFs()
	configPath := "./testdata/config.yaml"
	outputPath := "./testdata/output.yaml"
	require.NoError(t, afero.WriteFile(fs, configPath, []byte(configFile()), 0o644))
	require.NoError(t, afero.WriteFile(fs, "./testdata/openapi.yaml", []byte(openapiFile()), 0o644))

	err := runOpenapi2crd(context.Background(), fs, &RunnerConfig{
		Input:     configPath,
		Output:    outputPath,
		Overwrite: true,
	})
	require.NoError(t, err)

	data, err := afero.ReadFile(fs, outputPath)
	require.NoError(t, err)
	var crd apiextensionsv1.CustomResourceDefinition
	require.NoError(t, yaml.Unmarshal(data, &crd))

	rootSchema := crd.Spec.Versions[0].Schema.OpenAPIV3Schema
	entry := rootSchema.Properties["spec"].Properties["v1"].Properties["entry"]
	name := entry.Properties["name"]
	assert.Equal(t, apiextensionsv1.ValidationRules{{
		Rule:    "self == oldSelf",
		Message: "name cannot be changed after creation",
	}}, name.XValidations)
	assert.Empty(t, entry.Properties["description"].XValidations)

	var internalSchema apiextensions.JSONSchemaProps
	require.NoError(t, apiextensionsv1.Convert_v1_JSONSchemaProps_To_apiextensions_JSONSchemaProps(rootSchema, &internalSchema, nil))
	structuralSchema, err := schema.NewStructural(&internalSchema)
	require.NoError(t, err)
	validator := cel.NewValidator(structuralSchema, true, 100000)
	create := map[string]interface{}{"spec": map[string]interface{}{"v1": map[string]interface{}{"entry": map[string]interface{}{"name": "before"}}}}
	createErrors, _ := validator.Validate(context.Background(), field.NewPath("resource"), structuralSchema, create, nil, 1000000)
	assert.Empty(t, createErrors)

	unchanged := map[string]interface{}{"spec": map[string]interface{}{"v1": map[string]interface{}{"entry": map[string]interface{}{"name": "before"}}}}
	unchangedErrors, _ := validator.Validate(context.Background(), field.NewPath("resource"), structuralSchema, unchanged, create, 1000000)
	assert.Empty(t, unchangedErrors)

	changed := map[string]interface{}{"spec": map[string]interface{}{"v1": map[string]interface{}{"entry": map[string]interface{}{"name": "after"}}}}
	changedErrors, _ := validator.Validate(context.Background(), field.NewPath("resource"), structuralSchema, changed, create, 1000000)
	require.NotEmpty(t, changedErrors)
	assert.Contains(t, changedErrors.ToAggregate().Error(), "name cannot be changed after creation")
}

func TestRunOpenapi2crdCELValidationMissingTarget(t *testing.T) {
	tests := []struct {
		name    string
		config  string
		wantErr string
	}{
		{
			name:    "misspelled property",
			config:  configFileWithProperty("naem", false),
			wantErr: `entry mapping property "naem": final CRD schema property is absent`,
		},
		{
			name:    "filtered property",
			config:  configFileWithProperty("name", true),
			wantErr: `entry mapping property "name": final CRD schema property is absent`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fs := afero.NewMemMapFs()
			require.NoError(t, afero.WriteFile(fs, "./testdata/config.yaml", []byte(test.config), 0o644))
			require.NoError(t, afero.WriteFile(fs, "./testdata/openapi.yaml", []byte(openapiFile()), 0o644))
			err := runOpenapi2crd(context.Background(), fs, &RunnerConfig{
				Input:     "./testdata/config.yaml",
				Output:    "./testdata/output.yaml",
				Overwrite: true,
			})
			assert.ErrorContains(t, err, test.wantErr)
		})
	}
}

func configFile() string {
	return `kind: Config
apiVersion: atlas2crd.mongodb.com/v1alpha1
spec:
  pluginSets:
    - name: example
      default: true
      plugins:
        - base
        - major_version
        - parameters
        - entry
        - extensions
        - status
  openapi:
    - name: v1
      path: ./testdata/openapi.yaml
  crd:
    - gvk:
        version: v1
        kind: Example
        group: example.generated.mongodb.com
      categories:
        - example
      shortNames:
        - ex
      mappings:
        - majorVersion: v1
          openAPIRef:
            name: v1
          entry:
            schema: "ExampleRequest"
            extensions:
              - property: name
                x-kubernetes-validations:
                  - rule: self == oldSelf
                    message: name cannot be changed after creation
          status:
            schema: "ExampleResponse"`
}

func openapiFile() string {
	return `openapi: 3.0.0
info:
  title: Example API
  version: 1.0.0
components:
  schemas:
    ExampleRequest:
      type: object
      properties:
        name:
          type: string
        description:
          type: string
    ExampleResponse:
      type: object
      properties:
        id:
          type: string
        name:
          type: string
        description:
          type: string
paths:
  /example:
    post:
      summary: Create an example
      requestBody:
        content:
          application/json:
            schema:
              $ref: '#/components/schemas/ExampleRequest'
      responses:
        '200':
          description: Successful response
          content:
            application/json:
              schema: 
                $ref: '#/components/schemas/ExampleResponse'`
}

func configFileWithProperty(property string, skip bool) string {
	config := strings.Replace(configFile(), "property: name", "property: "+property, 1)
	if skip {
		config = strings.Replace(config, "        - extensions\n", "        - extensions\n        - skipped_properties\n", 1)
		config = strings.Replace(config, "          entry:\n            schema: \"ExampleRequest\"\n", "          entry:\n            schema: \"ExampleRequest\"\n            filters:\n              skipProperties:\n                - \"$.name\"\n", 1)
	}
	return config
}
