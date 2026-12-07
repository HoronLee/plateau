package biz

import "errors"

var (
	ErrNotFound                        = errors.New("resource not found")
	ErrOrganizationNotFound            = errors.New("organization not found")
	ErrProjectNotFound                 = errors.New("project not found")
	ErrServiceAccountNotFound          = errors.New("service account not found")
	ErrUserNotFound                    = errors.New("user not found")
	ErrKeyNotFound                     = errors.New("service account key not found")
	ErrAlreadyExists                   = errors.New("resource already exists")
	ErrSlugAlreadyExists               = errors.New("slug already exists")
	ErrEtagMismatch                    = errors.New("etag mismatch")
	ErrInvalidState                    = errors.New("invalid state transition")
	ErrOrganizationFrozen              = errors.New("organization is frozen")
	ErrProjectDeleted                  = errors.New("project is deleted")
	ErrPersonalImmutable               = errors.New("personal organization does not allow this operation")
	ErrHasActiveProjects               = errors.New("organization still has active projects")
	ErrLastOwnerProtected              = errors.New("organization must retain at least one owner")
	ErrNotOrganizationMember           = errors.New("user must be an organization member first")
	ErrCrossOrganizationServiceAccount = errors.New("service account belongs to a different organization")
	ErrOwnerRoleRestricted             = errors.New("only organization owners can grant or modify owner roles")
	ErrKeyLimitExceeded                = errors.New("service account key limit exceeded")
	ErrInvalidKeyExpiration            = errors.New("invalid service account key expiration")
	ErrInvalidArgument                 = errors.New("invalid argument")
	ErrDownstreamUnavailable           = errors.New("downstream dependency unavailable")
)
