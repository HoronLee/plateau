package biz

const (
	// DefaultControlLocation is the management control-plane cluster location storing DevOps CRs.
	DefaultControlLocation = "local"

	// DefaultPageSize is used when List requests omit page_size.
	DefaultPageSize = 50
	// MaxPageSize caps List page_size to protect cluster API calls.
	MaxPageSize = 1000
)
