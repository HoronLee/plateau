package assets

import _ "embed"

// OpenAPI embeds the generated OpenAPI specification for the DevOps HTTP API.
//
//go:embed openapi.yaml
var OpenAPI []byte
