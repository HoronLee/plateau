package assets

import "embed"

// MailFS contains Identity-owned templates and images compiled into the service binary.
//
//go:embed mailTemplate/*.html mailTemplate/logo.png
var MailFS embed.FS

// OpenAPI embeds the generated OpenAPI specification for identity.service.
//
//go:embed openapi.yaml
var OpenAPI []byte
