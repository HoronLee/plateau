package oidc

import (
	"slices"
	"time"
)

type refreshTokenRequest struct {
	tokenID            string
	tokenSessionID     string
	clientID           string
	subject            string
	scopes             []string
	resources          []string
	effectiveResources []string
	authTime           time.Time
	amr                []string
}

func (request *refreshTokenRequest) GetAMR() []string { return slices.Clone(request.amr) }

func (request *refreshTokenRequest) GetAudience() []string {
	if len(request.effectiveResources) > 0 {
		return slices.Clone(request.effectiveResources)
	}
	if len(request.resources) > 0 {
		return slices.Clone(request.resources)
	}
	return []string{request.clientID}
}

func (request *refreshTokenRequest) applyRequestedResources(requested []string) error {
	narrowed, err := narrowResources(request.resources, requested)
	if err != nil {
		return err
	}
	request.effectiveResources = narrowed
	return nil
}

func (request *refreshTokenRequest) GetAuthTime() time.Time { return request.authTime }

func (request *refreshTokenRequest) GetClientID() string { return request.clientID }

func (request *refreshTokenRequest) GetScopes() []string { return slices.Clone(request.scopes) }

func (request *refreshTokenRequest) GetSubject() string { return request.subject }

func (request *refreshTokenRequest) SetCurrentScopes(scopes []string) {
	request.scopes = slices.Clone(scopes)
}
