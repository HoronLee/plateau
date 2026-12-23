/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package devops

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"time"

	resourcemanagerv1 "github.com/HoronLee/plateau/api/gen/go/plateau/resourcemanager/v1"
	oidcpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/oidc/v1"
	plateaugrpc "github.com/HoronLee/plateau/transport/client/grpc"
	clientv1 "github.com/Servora-Kit/servora/api/go/servora/transport/client/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
)

const (
	managedRegistryAccountID   = "devops-registry"
	managedRegistryDisplayName = "DevOps Registry"
	managedRegistryKeyLabel    = "managed-by:plateau-controller"
)

// RegistryCredentialProvisioner ensures the project-scoped OCI registry credential exists and returns a .dockerconfigjson payload.
type RegistryCredentialProvisioner interface {
	EnsureRegistryDockerConfig(ctx context.Context, projectID, registryHost string) ([]byte, error)
}

// GRPCRegistryCredentialProvisioner provisions project-level registry credentials via ResourceManager gRPC.
type GRPCRegistryCredentialProvisioner struct {
	serviceAccounts resourcemanagerv1.ServiceAccountServiceClient
	memberships     resourcemanagerv1.MembershipServiceClient
}

// NewGRPCRegistryCredentialProvisioner dials ResourceManager using OIDC client_credentials and constructs a provisioner.
func NewGRPCRegistryCredentialProvisioner(
	endpoint string,
	oidcCfg *oidcpb.OIDCClient,
	logger *slog.Logger,
) (*GRPCRegistryCredentialProvisioner, func(), error) {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return nil, nil, fmt.Errorf("resourcemanager gRPC endpoint is required")
	}
	const serviceName = "resourcemanager.service"
	clientCfg := &clientv1.Client{
		Services: []*clientv1.Client_Service{
			{
				Name: serviceName,
				Endpoints: []*clientv1.Client_Endpoint{
					{
						Protocol: "grpc",
						Endpoint: endpoint,
						Timeout:  durationpb.New(10 * time.Second),
					},
				},
			},
		},
	}
	dialer, cleanup, err := plateaugrpc.NewServiceDialer(
		"controller/resourcemanager",
		clientCfg,
		nil,
		nil,
		oidcCfg,
		nil,
		logger,
	)
	if err != nil {
		return nil, nil, fmt.Errorf("create resourcemanager service dialer: %w", err)
	}
	saClient, err := plateaugrpc.DialClient(dialer, serviceName, resourcemanagerv1.NewServiceAccountServiceClient)
	if err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("dial resourcemanager service account client: %w", err)
	}
	memberClient, err := plateaugrpc.DialClient(dialer, serviceName, resourcemanagerv1.NewMembershipServiceClient)
	if err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("dial resourcemanager membership client: %w", err)
	}
	return &GRPCRegistryCredentialProvisioner{
		serviceAccounts: saClient,
		memberships:     memberClient,
	}, cleanup, nil
}

// EnsureRegistryDockerConfig idempotently ensures the project's managed devops-registry service account has
// PROJECT_ROLE_EDITOR and a freshly issued key, returning a standard .dockerconfigjson payload.
func (p *GRPCRegistryCredentialProvisioner) EnsureRegistryDockerConfig(
	ctx context.Context,
	projectID, registryHost string,
) ([]byte, error) {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return nil, fmt.Errorf("project ID is required")
	}
	registryHost = normalizeRegistryHost(registryHost)
	if registryHost == "" {
		return nil, fmt.Errorf("registry host is required")
	}

	parent := resourcemanagerv1.NewProjectName(projectID).MustFormat()
	sa, err := p.ensureServiceAccount(ctx, parent)
	if err != nil {
		return nil, err
	}

	if err := p.ensureEditorRole(ctx, projectID, parent, sa.GetServiceAccountId()); err != nil {
		return nil, err
	}

	if err := p.pruneManagedKeys(ctx, sa.GetName()); err != nil {
		return nil, err
	}

	issued, err := p.serviceAccounts.IssueServiceAccountKey(ctx, &resourcemanagerv1.IssueServiceAccountKeyRequest{
		Parent:      sa.GetName(),
		DisplayName: managedRegistryKeyLabel,
	})
	if err != nil {
		return nil, fmt.Errorf("issue service account key: %w", err)
	}
	return BuildDockerConfigJSON(registryHost, sa.GetOauth2ClientId(), issued.GetClientSecret())
}

func (p *GRPCRegistryCredentialProvisioner) ensureServiceAccount(
	ctx context.Context,
	parent string,
) (*resourcemanagerv1.ServiceAccount, error) {
	sa, err := p.findManagedServiceAccount(ctx, parent)
	if err != nil {
		return nil, err
	}
	if sa != nil {
		return sa, nil
	}

	created, err := p.serviceAccounts.CreateServiceAccount(ctx, &resourcemanagerv1.CreateServiceAccountRequest{
		Parent:    parent,
		AccountId: managedRegistryAccountID,
		ServiceAccount: &resourcemanagerv1.ServiceAccount{
			DisplayName: proto.String(managedRegistryDisplayName),
			Description: proto.String("Plateau DevOps managed registry push/pull identity"),
		},
	})
	if err == nil {
		return created, nil
	}
	if resourcemanagerv1.IsServiceAccountErrorReasonAlreadyExists(err) {
		sa, findErr := p.findManagedServiceAccount(ctx, parent)
		if findErr != nil {
			return nil, findErr
		}
		if sa != nil {
			return sa, nil
		}
	}
	return nil, fmt.Errorf("create managed service account: %w", err)
}

func (p *GRPCRegistryCredentialProvisioner) findManagedServiceAccount(
	ctx context.Context,
	parent string,
) (*resourcemanagerv1.ServiceAccount, error) {
	var pageToken string
	for {
		resp, err := p.serviceAccounts.ListServiceAccounts(ctx, &resourcemanagerv1.ListServiceAccountsRequest{
			Parent:    parent,
			PageSize:  100,
			PageToken: pageToken,
		})
		if err != nil {
			return nil, fmt.Errorf("list service accounts: %w", err)
		}
		for _, item := range resp.GetServiceAccounts() {
			if item.GetAccountId() == managedRegistryAccountID {
				return item, nil
			}
		}
		pageToken = resp.GetNextPageToken()
		if pageToken == "" {
			return nil, nil
		}
	}
}

func (p *GRPCRegistryCredentialProvisioner) ensureEditorRole(
	ctx context.Context,
	projectID, parent, saID string,
) error {
	actorType := resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT
	_, err := p.memberships.AddProjectMember(ctx, &resourcemanagerv1.AddProjectMemberRequest{
		Parent: parent,
		ProjectMember: &resourcemanagerv1.ProjectMember{
			ActorType: actorType.Enum(),
			ActorId:   proto.String(saID),
			Roles:     []resourcemanagerv1.ProjectRole{resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR},
		},
	})
	if err == nil {
		return nil
	}
	if !resourcemanagerv1.IsMembershipErrorReasonAlreadyExists(err) {
		return fmt.Errorf("add project member for managed service account: %w", err)
	}

	// Ensure existing membership still includes EDITOR.
	memberID := "service_account-" + saID
	memberName := resourcemanagerv1.NewProjectMemberName(projectID, memberID).MustFormat()
	var pageToken string
	for {
		resp, listErr := p.memberships.ListProjectMembers(ctx, &resourcemanagerv1.ListProjectMembersRequest{
			Parent:    parent,
			PageSize:  100,
			PageToken: pageToken,
		})
		if listErr != nil {
			return fmt.Errorf("list project members: %w", listErr)
		}
		for _, m := range resp.GetProjectMembers() {
			if m.GetActorType() == actorType && m.GetActorId() == saID {
				if slices.Contains(m.GetRoles(), resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR) ||
					slices.Contains(m.GetRoles(), resourcemanagerv1.ProjectRole_PROJECT_ROLE_ADMIN) {
					return nil
				}
				roles := append(slices.Clone(m.GetRoles()), resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR)
				_, updErr := p.memberships.UpdateProjectMember(ctx, &resourcemanagerv1.UpdateProjectMemberRequest{
					ProjectMember: &resourcemanagerv1.ProjectMember{
						Name:  memberName,
						Roles: roles,
					},
				})
				if updErr != nil {
					return fmt.Errorf("update project member roles: %w", updErr)
				}
				return nil
			}
		}
		pageToken = resp.GetNextPageToken()
		if pageToken == "" {
			return nil
		}
	}
}

func (p *GRPCRegistryCredentialProvisioner) pruneManagedKeys(ctx context.Context, saName string) error {
	var pageToken string
	for {
		resp, err := p.serviceAccounts.ListServiceAccountKeys(ctx, &resourcemanagerv1.ListServiceAccountKeysRequest{
			Parent:    saName,
			PageSize:  100,
			PageToken: pageToken,
		})
		if err != nil {
			return fmt.Errorf("list service account keys: %w", err)
		}
		for _, key := range resp.GetKeys() {
			if key.GetDisplayName() != managedRegistryKeyLabel {
				continue
			}
			if _, delErr := p.serviceAccounts.DeleteServiceAccountKey(ctx, &resourcemanagerv1.DeleteServiceAccountKeyRequest{
				Name: key.GetName(),
			}); delErr != nil && !resourcemanagerv1.IsServiceAccountErrorReasonKeyNotFound(delErr) {
				return fmt.Errorf("delete stale managed service account key: %w", delErr)
			}
		}
		pageToken = resp.GetNextPageToken()
		if pageToken == "" {
			return nil
		}
	}
}

// BuildDockerConfigJSON encodes standard Kubernetes .dockerconfigjson credentials for one registry host.
func BuildDockerConfigJSON(registryHost, username, password string) ([]byte, error) {
	host := normalizeRegistryHost(registryHost)
	if host == "" {
		return nil, fmt.Errorf("registry host is empty")
	}
	payload := map[string]any{
		"auths": map[string]any{
			host: map[string]string{
				"username": username,
				"password": password,
				"auth":     base64.StdEncoding.EncodeToString([]byte(username + ":" + password)),
			},
		},
	}
	return json.Marshal(payload)
}

func normalizeRegistryHost(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if strings.Contains(trimmed, "://") {
		if parsed, err := url.Parse(trimmed); err == nil && parsed.Host != "" {
			return parsed.Host
		}
	}
	return strings.Trim(trimmed, "/")
}
