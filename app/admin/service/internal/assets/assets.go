// Package assets embeds static service assets such as generated OpenAPI documents.
package assets

import _ "embed"

// OpenAPI embeds the generated OpenAPI specification for admin.service.
//
//go:embed openapi.yaml
var OpenAPI []byte
