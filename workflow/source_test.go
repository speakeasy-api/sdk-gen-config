package workflow_test

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/speakeasy-api/openapi/pointer"
	"github.com/speakeasy-api/sdk-gen-config/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

func TestLocationStringResolve_EnvSubstitutions(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		val  workflow.LocationString
		want string
	}{
		{
			name: "simple substitution",
			env:  map[string]string{"SDKGEN_ROOT": "/tmp"},
			val:  "${SDKGEN_ROOT}/spec.yaml",
			want: "/tmp/spec.yaml",
		},
		{
			name: "fallback substitution",
			env:  map[string]string{"SDKGEN_OPTION": ""},
			val:  "${SDKGEN_OPTION:-default-value}",
			want: "default-value",
		},
		{
			name: "colon plus substitution",
			env:  map[string]string{"SDKGEN_FEATURE": "enabled"},
			val:  "/config${SDKGEN_FEATURE:+/premium}",
			want: "/config/premium",
		},
		{
			name: "multiple substitutions",
			env: map[string]string{
				"SDKGEN_HOST":    "api.example.com",
				"SDKGEN_VERSION": "v1",
			},
			val:  "https://${SDKGEN_HOST}/${SDKGEN_VERSION}",
			want: "https://api.example.com/v1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for key, value := range tt.env {
				t.Setenv(key, value)
			}

			result := tt.val.Resolve()

			assert.Equal(t, tt.want, result)
		})
	}
}

func TestSource_Validate(t *testing.T) {
	type args struct {
		source workflow.Source
	}
	tests := []struct {
		name          string
		args          args
		wantErr       error
		skipRoundTrip bool // skip marshal/unmarshal/validate roundtrip (e.g. source refs need workflow context)
	}{
		{
			name: "simple source successfully validates",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "openapi.yaml",
						},
					},
				},
			},
			wantErr: nil,
		},
		{
			name: "simple source of reference path successfully validates",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "~/openapi.yaml",
						},
					},
				},
			},
			wantErr: nil,
		},
		{
			name: "simple source of absolute path",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "/openapi.yaml",
						},
					},
				},
			},
			wantErr: nil,
		},
		{
			name: "simple source successfully validates if output matches input",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "openapi.yaml",
						},
					},
					Output: pointer.From("openapi.yaml"),
				},
			},
			wantErr: nil,
		},
		{
			name: "simple source fails if local input does not exist",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "openapi.yaml",
						},
					},
				},
			},
			wantErr: fmt.Errorf("failed to get output location: input file openapi.yaml does not exist"),
		},
		{
			name: "source with multiple documents successfully validates",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "openapi.yaml",
						},
						{
							Location: "openapi1.yaml",
						},
						{
							Location: "http://example.com/openapi.yaml",
						},
						{
							Location: "http://example.com/openapi1.yaml",
							Auth: &workflow.Auth{
								Header: "Authorization",
								Secret: "$AUTH_TOKEN",
							},
						},
					},
					Overlays: []workflow.Overlay{
						{Document: &workflow.Document{Location: "overlay.yaml"}},
						{Document: &workflow.Document{Location: "http://example.com/overlay.yaml"}},
					},
					Output: pointer.From("openapi.yaml"),
				},
			},
			wantErr: nil,
		},
		{
			name: "source with multiple overlays succeeds if output is not yaml",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "openapi.yaml",
						},
					},
					Overlays: []workflow.Overlay{
						{Document: &workflow.Document{Location: "overlay.yaml"}},
						{Document: &workflow.Document{Location: "overlay.yaml"}},
					},
					Output: pointer.From("openapi.json"),
				},
			},
			wantErr: nil,
		},
		{
			name: "fails with no inputs",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{},
					Overlays: []workflow.Overlay{
						{Document: &workflow.Document{Location: "overlay.yaml"}},
					},
				},
			},
			wantErr: fmt.Errorf("no inputs found"),
		},
		{
			name: "input fails with no location",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{},
					},
				},
			},
			wantErr: fmt.Errorf("failed to validate input 0: location is required"),
		},
		{
			name: "local input fails with auth details",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "openapi.yaml",
							Auth: &workflow.Auth{
								Header: "Authorization",
								Secret: "$AUTH_TOKEN",
							},
						},
					},
				},
			},
			wantErr: fmt.Errorf("failed to validate input 0: auth is only supported for remote documents"),
		},
		{
			name: "remote input fails when secret is not an env var ref",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "http://example.com/openapi.yaml",
							Auth: &workflow.Auth{
								Header: "Authorization",
								Secret: "some-secret",
							},
						},
					},
				},
			},
			wantErr: fmt.Errorf("failed to validate input 0: failed to validate authSecret: secret must be a environment variable reference (ie $MY_SECRET)"),
		},
		{
			name: "source ref input successfully validates",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "source:other-source",
						},
					},
					Output: pointer.From("output.yaml"),
				},
			},
			skipRoundTrip: true, // roundtrip validation needs the referenced source in the workflow
		},
		{
			name: "source ref input with auth fails",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "source:other-source",
							Auth: &workflow.Auth{
								Header: "Authorization",
								Secret: "$AUTH_TOKEN",
							},
						},
					},
					Output: pointer.From("output.yaml"),
				},
			},
			wantErr: fmt.Errorf("failed to validate input 0: auth is not supported for source references"),
		},
		{
			name: "overlay fails with no location",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "openapi.yaml",
						},
					},
					Overlays: []workflow.Overlay{{
						Document: &workflow.Document{},
					}},
				},
			},
			wantErr: fmt.Errorf("failed to validate overlay 0: failed to validate overlay document: location is required"),
		},
		{
			name: "overlay fails with no fallbackCodeSamplesLanguage",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "openapi.yaml",
						},
					},
					Overlays: []workflow.Overlay{{
						FallbackCodeSamples: &workflow.FallbackCodeSamples{},
					}},
				},
			},
			wantErr: fmt.Errorf("failed to validate overlay 0: failed to validate overlay fallbackCodeSamples: fallbackCodeSamplesLanguage is required"),
		},
		{
			name: "overlay with fallbackCodeSamplesLanguage",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "openapi.yaml",
						},
					},
					Overlays: []workflow.Overlay{{
						FallbackCodeSamples: &workflow.FallbackCodeSamples{
							FallbackCodeSamplesLanguage: "python",
						},
					}},
				},
			},
		},
		{
			name: "registry success",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "openapi.yaml",
						},
					},
					Registry: &workflow.SourceRegistry{
						Location: "registry.speakeasyapi.dev/org/workspace/image",
					},
				},
			},
		},
		{
			name: "registry fails with invalid location",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "openapi.yaml",
						},
					},
					Registry: &workflow.SourceRegistry{
						Location: "registry.speakeasyapi.dev/not-enough-parts",
					},
				},
			},
			wantErr: fmt.Errorf("failed to validate registry: registry location should look like registry.speakeasyapi.dev/<org>/<workspace>/<image>"),
		},
		{
			name: "registry fails with no location",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "openapi.yaml",
						},
					},
					Registry: &workflow.SourceRegistry{},
				},
			},
			wantErr: fmt.Errorf("failed to validate registry: location is required"),
		},
		{
			name: "transformations success",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "openapi.yaml",
						},
					},
					Transformations: []workflow.Transformation{
						{
							RemoveUnused: pointer.From(true),
						},
					},
				},
			},
		},
		{
			name: "transformations multiple types invalid",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "openapi.yaml",
						},
					},
					Transformations: []workflow.Transformation{
						{
							RemoveUnused: pointer.From(true),
							Cleanup:      pointer.From(true),
						},
					},
				},
			},
			wantErr: fmt.Errorf("failed to validate transformation 0: transformation must have exactly one of removeUnused, filterOperations, cleanup, format, jqSymbolicExecution, normalize"),
		},
		{
			name: "transformations filter success",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "openapi.yaml",
						},
					},
					Transformations: []workflow.Transformation{
						{
							FilterOperations: &workflow.FilterOperationsOptions{
								Operations: "abc, def",
							},
						},
					},
				},
			},
		},
		{
			name: "transformations filter success multiline",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "openapi.yaml",
						},
					},
					Transformations: []workflow.Transformation{
						{
							FilterOperations: &workflow.FilterOperationsOptions{
								Operations: `>
    - abc
 	- def`,
							},
						},
					},
				},
			},
		},
		{
			name: "transformations filter invalid empty",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "openapi.yaml",
						},
					},
					Transformations: []workflow.Transformation{
						{
							FilterOperations: &workflow.FilterOperationsOptions{
								Operations: `>
`,
							},
						},
					},
				},
			},
			wantErr: fmt.Errorf("failed to validate transformation 0: filterOperations.operations must not be empty"),
		},
		{
			name: "transformations filter invalid include/exclude",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "openapi.yaml",
						},
					},
					Transformations: []workflow.Transformation{
						{
							FilterOperations: &workflow.FilterOperationsOptions{
								Operations: "abc, def",
								Include:    pointer.From(true),
								Exclude:    pointer.From(true),
							},
						},
					},
				},
			},
			wantErr: fmt.Errorf("failed to validate transformation 0: filterOperations.include and filterOperations.exclude cannot both be set"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.wantErr == nil {
				workDir, err := createLocalFiles(tt.args.source)
				require.NoError(t, err)
				defer os.RemoveAll(workDir)

				err = os.Chdir(workDir)
				require.NoError(t, err)
			}

			err := tt.args.source.Validate()
			if tt.wantErr != nil {
				assert.EqualError(t, err, tt.wantErr.Error())
			} else {
				assert.NoError(t, err)
			}

			if tt.wantErr == nil && !tt.skipRoundTrip {
				// Marshal to yaml
				w := workflow.Workflow{
					Version:          workflow.WorkflowVersion,
					SpeakeasyVersion: "latest",
					Sources: map[string]workflow.Source{
						"source": tt.args.source,
					},
				}
				data, err := yaml.Marshal(w)
				require.NoError(t, err)

				// Unmarshal yaml
				var w2 workflow.Workflow
				err = yaml.Unmarshal(data, &w2)
				require.NoError(t, err)

				// Validate
				err = w2.Validate([]string{})

				assert.NoError(t, err)
			}
		})
	}
}

func TestSource_GetOutputLocation(t *testing.T) {
	type args struct {
		source workflow.Source
	}
	tests := []struct {
		name               string
		args               args
		wantOutputLocation string
	}{
		{
			name: "simple source returns input location as output location",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "openapi.yaml",
						},
					},
				},
			},
			wantOutputLocation: "openapi.yaml",
		},
		{
			name: "simple remote source returns auto-generated output location",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "http://example.com/openapi.json",
						},
					},
				},
			},
			wantOutputLocation: ".speakeasy/temp/registry_e8ba45.json",
		},
		{
			name: "simple remote source without extension returns auto-generated output location assumed to be yaml",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "http://example.com/openapi",
						},
					},
				},
			},
			wantOutputLocation: ".speakeasy/temp/registry_94359d.yaml",
		},
		{
			name: "source with multiple inputs returns specified output location",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "openapi.yaml",
						},
						{
							Location: "openapi1.yaml",
						},
					},
					Output: pointer.From("merged.yaml"),
				},
			},
			wantOutputLocation: "merged.yaml",
		},
		{
			name: "source with multiple inputs returns auto-generated output location",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "openapi.yaml",
						},
						{
							Location: "openapi1.yaml",
						},
					},
				},
			},
			wantOutputLocation: ".speakeasy/temp/output_6a0196.yaml",
		},
		{
			name: "source with overlays returns specified output location",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "openapi.yaml",
						},
					},
					Overlays: []workflow.Overlay{
						{Document: &workflow.Document{Location: "overlay.yaml"}},
					},
					Output: pointer.From("processed.yaml"),
				},
			},
			wantOutputLocation: "processed.yaml",
		},
		{
			name: "source with overlays returns auto-generated output location",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "openapi.yaml",
						},
					},
					Overlays: []workflow.Overlay{
						{Document: &workflow.Document{Location: "overlay.yaml"}},
					},
				},
			},
			wantOutputLocation: ".speakeasy/temp/output_d910ba.yaml",
		},
		{
			name: "source ref input returns auto-generated output location",
			args: args{
				source: workflow.Source{
					Inputs: []workflow.Document{
						{
							Location: "source:other-source",
						},
					},
				},
			},
			wantOutputLocation: ".speakeasy/temp/output_",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			workDir, err := createLocalFiles(tt.args.source)
			require.NoError(t, err)
			defer os.RemoveAll(workDir)

			err = os.Chdir(workDir)
			require.NoError(t, err)

			err = tt.args.source.Validate()
			require.NoError(t, err)

			outputLocation, err := tt.args.source.GetOutputLocation()
			require.NoError(t, err)

			assert.Contains(t, outputLocation, tt.wantOutputLocation)
		})
	}
}

func TestDocument_IsSourceRef(t *testing.T) {
	tests := []struct {
		name     string
		location workflow.LocationString
		wantRef  bool
		wantName string
	}{
		{
			name:     "source ref",
			location: "source:my-source",
			wantRef:  true,
			wantName: "my-source",
		},
		{
			name:     "source ref with hyphens and numbers",
			location: "source:api-v2-combined",
			wantRef:  true,
			wantName: "api-v2-combined",
		},
		{
			name:     "local file is not source ref",
			location: "openapi.yaml",
			wantRef:  false,
			wantName: "",
		},
		{
			name:     "remote URL is not source ref",
			location: "http://example.com/openapi.yaml",
			wantRef:  false,
			wantName: "",
		},
		{
			name:     "registry is not source ref",
			location: "registry.speakeasyapi.dev/org/ws/name",
			wantRef:  false,
			wantName: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := workflow.Document{Location: tt.location}
			assert.Equal(t, tt.wantRef, d.IsSourceRef())
			assert.Equal(t, tt.wantName, d.SourceRefName())
		})
	}
}

func TestSource_ParseSpeakeasyRegistryReference(t *testing.T) {
	// Examples:
	// registry.speakeasyapi.dev/org/workspace/name
	// registry.speakeasyapi.dev/org/workspace/name@sha256:1234567890abcdef
	// registry.speakeasyapi.dev/org/workspace/name:tag
	// Expected output:
	// NamespaceID: org/workspace/name, Reference: latest, NamespaceName: name

	type args struct {
		location string
	}
	tests := []struct {
		name string
		args args
		want *workflow.SpeakeasyRegistryDocument
	}{
		{
			name: "simple reference",
			args: args{
				location: "registry.speakeasyapi.dev/org/workspace/name",
			},
			want: &workflow.SpeakeasyRegistryDocument{
				NamespaceID:      "org/workspace/name",
				OrganizationSlug: "org",
				WorkspaceSlug:    "workspace",
				NamespaceName:    "name",
				Reference:        "latest",
			},
		},
		{
			name: "reference with sha256",
			args: args{
				location: "registry.speakeasyapi.dev/org/workspace/name@sha256:1234567890abcdef",
			},
			want: &workflow.SpeakeasyRegistryDocument{
				OrganizationSlug: "org",
				WorkspaceSlug:    "workspace",
				NamespaceID:      "org/workspace/name",
				NamespaceName:    "name",
				Reference:        "sha256:1234567890abcdef",
			},
		},
		{
			name: "reference with tag",
			args: args{
				location: "registry.speakeasyapi.dev/org/workspace/name:tag",
			},
			want: &workflow.SpeakeasyRegistryDocument{
				OrganizationSlug: "org",
				WorkspaceSlug:    "workspace",
				NamespaceID:      "org/workspace/name",
				NamespaceName:    "name",
				Reference:        "tag",
			},
		},
		{
			name: "reference with invalid format",
			args: args{
				location: "registry.speakeasyapi.dev/org/workspace",
			},
			want: nil,
		},
		{
			name: "reference with invalid format",
			args: args{
				location: "reg.speakeasyapi.dev/org/workspace/name",
			},
			want: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			registryDocument := workflow.ParseSpeakeasyRegistryReference(tt.args.location)
			assert.Equal(t, tt.want, registryDocument)
		})
	}
}

func createLocalFiles(s workflow.Source) (string, error) {
	tmpDir, err := os.MkdirTemp("", "workflow*")
	if err != nil {
		return "", err
	}

	for _, input := range s.Inputs {
		var filePath string
		if strings.HasPrefix(input.Location.Resolve(), "~/") {
			filePath = workflow.SanitizeFilePath(input.Location.Resolve())
		} else {
			filePath = filepath.Join(tmpDir, input.Location.Resolve())
		}
		_, err := url.ParseRequestURI(input.Location.Resolve())
		if err != nil {
			if err := createEmptyFile(filePath); err != nil {
				return "", err
			}
		}
	}

	for _, overlay := range s.Overlays {
		if overlay.Document != nil {
			_, err := url.ParseRequestURI(overlay.Document.Location.Resolve())
			if err != nil {
				if err := createEmptyFile(filepath.Join(tmpDir, overlay.Document.Location.Resolve())); err != nil {
					return "", err
				}
			}
		}
	}

	return tmpDir, nil
}

func createEmptyFile(path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}

	return f.Close()
}
