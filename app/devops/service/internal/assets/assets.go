package assets

import "embed"

// OpenAPI embeds the generated OpenAPI specification for the DevOps HTTP API.
//
//go:embed openapi.yaml
var OpenAPI []byte

// TektonFS embeds native Tekton Pipelines-as-Code starter PipelineRun templates.
//
//go:embed tekton/*.yaml.tmpl
var TektonFS embed.FS
