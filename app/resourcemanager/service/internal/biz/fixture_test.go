package biz_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	identityv1 "github.com/HoronLee/plateau/api/gen/go/plateau/identity/v1"
	resourcemanagerv1 "github.com/HoronLee/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/HoronLee/plateau/app/resourcemanager/service/internal/biz"
	"github.com/HoronLee/plateau/security/authz/openfga"
	corecrud "github.com/Servora-Kit/servora/crud"
	fgasdk "github.com/openfga/go-sdk"
	fgaclient "github.com/openfga/go-sdk/client"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func newAllowAllAuthorizer(t *testing.T) *openfga.Authorizer {
	return newCheckAuthorizer(t, func(_, _, _ string) bool { return true })
}

func newCheckAuthorizer(t *testing.T, allow func(user, relation, object string) bool) *openfga.Authorizer {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/check"):
			var body struct {
				TupleKey struct {
					User     string `json:"user"`
					Relation string `json:"relation"`
					Object   string `json:"object"`
				} `json:"tuple_key"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			_ = json.NewEncoder(w).Encode(map[string]bool{
				"allowed": allow(body.TupleKey.User, body.TupleKey.Relation, body.TupleKey.Object),
			})
		case strings.HasSuffix(r.URL.Path, "/batch-check"):
			var body struct {
				Checks []struct {
					CorrelationID string `json:"correlation_id"`
					TupleKey      struct {
						User     string `json:"user"`
						Relation string `json:"relation"`
						Object   string `json:"object"`
					} `json:"tuple_key"`
				} `json:"checks"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			res := make(map[string]map[string]bool, len(body.Checks))
			for _, item := range body.Checks {
				res[item.CorrelationID] = map[string]bool{
					"allowed": allow(item.TupleKey.User, item.TupleKey.Relation, item.TupleKey.Object),
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"result": res})
		case strings.HasSuffix(r.URL.Path, "/list-objects"):
			_, _ = w.Write([]byte(`{"objects":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	cli, err := fgaclient.NewSdkClient(&fgaclient.ClientConfiguration{
		ApiUrl:               srv.URL,
		StoreId:              "01ARZ3NDEKTSV4RRFFQ69G5FAV",
		AuthorizationModelId: "01ARZ3NDEKTSV4RRFFQ69G5FAW",
		RetryParams:          &fgasdk.RetryParams{MaxRetry: 1, MinWaitInMs: 1},
	})
	if err != nil {
		t.Fatalf("NewSdkClient: %v", err)
	}
	authz, err := openfga.NewDefault(cli)
	if err != nil {
		t.Fatalf("openfga.NewDefault: %v", err)
	}
	return authz
}

type failingAuthzRepo struct {
	err                    error
	setOrgFrozenErr        error
	setProjectDeletedErr   error
	lastBindOrgID          string
	lastBindOwnerID        string
	lastRemovedProjectIDs  []string
	orgFrozen              map[string]bool
	projectDeleted         map[string]bool
	bindOrgCalls           int
	bindProjectCalls       int
	setOrgRoleCalls        int
	removeOrgRolesCalls    int
	setProjectRoleCalls    int
	removeProjectRoleCalls int
	setOrgFrozenCalls      int
	setProjectDeletedCalls int
}

func (f *failingAuthzRepo) BindOrganization(_ context.Context, orgID, ownerUserID string) error {
	f.bindOrgCalls++
	f.lastBindOrgID = orgID
	f.lastBindOwnerID = ownerUserID
	return f.err
}

func (f *failingAuthzRepo) UnbindOrganization(context.Context, string, string) error {
	return f.err
}

func (f *failingAuthzRepo) BindProject(context.Context, string, string) error {
	f.bindProjectCalls++
	return f.err
}

func (f *failingAuthzRepo) UnbindProject(context.Context, string, string) error {
	return f.err
}

func (f *failingAuthzRepo) SetOrganizationRole(context.Context, string, string, resourcemanagerv1.OrganizationRole) error {
	f.setOrgRoleCalls++
	return f.err
}

func (f *failingAuthzRepo) RemoveOrganizationRoles(_ context.Context, _, _ string, projectIDs []string) error {
	f.removeOrgRolesCalls++
	f.lastRemovedProjectIDs = slices.Clone(projectIDs)
	return f.err
}

func (f *failingAuthzRepo) SetProjectRoles(context.Context, string, resourcemanagerv1.MemberActorType, string, []resourcemanagerv1.ProjectRole) error {
	f.setProjectRoleCalls++
	return f.err
}

func (f *failingAuthzRepo) RemoveProjectRoles(_ context.Context, _ resourcemanagerv1.MemberActorType, _ string, projectIDs ...string) error {
	f.removeProjectRoleCalls++
	f.lastRemovedProjectIDs = slices.Clone(projectIDs)
	return f.err
}

func (f *failingAuthzRepo) SetOrganizationFrozen(_ context.Context, orgID string, frozen bool) error {
	f.setOrgFrozenCalls++
	if f.setOrgFrozenErr != nil {
		return f.setOrgFrozenErr
	}
	if f.err != nil {
		return f.err
	}
	if f.orgFrozen == nil {
		f.orgFrozen = make(map[string]bool)
	}
	f.orgFrozen[orgID] = frozen
	return nil
}

func (f *failingAuthzRepo) SetProjectDeleted(_ context.Context, projectID string, deleted bool) error {
	f.setProjectDeletedCalls++
	if f.setProjectDeletedErr != nil {
		return f.setProjectDeletedErr
	}
	if f.err != nil {
		return f.err
	}
	if f.projectDeleted == nil {
		f.projectDeleted = make(map[string]bool)
	}
	f.projectDeleted[projectID] = deleted
	return nil
}

type fakeOrgRepo struct {
	orgs                     map[string]*resourcemanagerv1.Organization
	personalByOwner          map[string]*resourcemanagerv1.Organization
	createRaceExisting       *resourcemanagerv1.Organization
	hardDeletedOrgIDs        []string
	getPersonalLookupCounter int
}

func newFakeOrgRepo() *fakeOrgRepo {
	return &fakeOrgRepo{
		orgs:            make(map[string]*resourcemanagerv1.Organization),
		personalByOwner: make(map[string]*resourcemanagerv1.Organization),
	}
}

func (r *fakeOrgRepo) CreateWithOwner(_ context.Context, org *resourcemanagerv1.Organization, ownerUserID string) (*resourcemanagerv1.Organization, error) {
	if r.createRaceExisting != nil {
		r.personalByOwner[ownerUserID] = proto.Clone(r.createRaceExisting).(*resourcemanagerv1.Organization)
		r.orgs[r.createRaceExisting.GetOrganizationId()] = proto.Clone(r.createRaceExisting).(*resourcemanagerv1.Organization)
		return nil, biz.ErrAlreadyExists
	}
	copied := proto.Clone(org).(*resourcemanagerv1.Organization)
	r.orgs[copied.GetOrganizationId()] = copied
	if copied.GetKind() == resourcemanagerv1.OrganizationKind_ORGANIZATION_KIND_PERSONAL {
		r.personalByOwner[ownerUserID] = copied
	}
	return proto.Clone(copied).(*resourcemanagerv1.Organization), nil
}

func (r *fakeOrgRepo) HardDeleteWithMembers(_ context.Context, orgID string) error {
	r.hardDeletedOrgIDs = append(r.hardDeletedOrgIDs, orgID)
	if existing, ok := r.orgs[orgID]; ok {
		delete(r.orgs, orgID)
		if existing.GetOwnerUserId() != "" {
			delete(r.personalByOwner, existing.GetOwnerUserId())
		}
	}
	return nil
}

func (r *fakeOrgRepo) Get(_ context.Context, orgID string, _ bool) (*resourcemanagerv1.Organization, error) {
	org, ok := r.orgs[orgID]
	if !ok {
		return nil, biz.ErrNotFound
	}
	return proto.Clone(org).(*resourcemanagerv1.Organization), nil
}

func (r *fakeOrgRepo) GetPersonalByOwner(_ context.Context, ownerUserID string) (*resourcemanagerv1.Organization, error) {
	r.getPersonalLookupCounter++
	org, ok := r.personalByOwner[ownerUserID]
	if !ok {
		return nil, biz.ErrNotFound
	}
	return proto.Clone(org).(*resourcemanagerv1.Organization), nil
}

func (r *fakeOrgRepo) List(context.Context, corecrud.ListQuery, []string, []string, bool) (corecrud.ListResult[*resourcemanagerv1.Organization], error) {
	return corecrud.ListResult[*resourcemanagerv1.Organization]{}, nil
}

func (r *fakeOrgRepo) Update(context.Context, string, corecrud.PreparedUpdate[*resourcemanagerv1.Organization], string) (*resourcemanagerv1.Organization, error) {
	return nil, nil
}

func (r *fakeOrgRepo) SoftDelete(context.Context, string, string, string) (*resourcemanagerv1.Organization, error) {
	return nil, nil
}

func (r *fakeOrgRepo) Undelete(context.Context, string, string, string) (*resourcemanagerv1.Organization, error) {
	return nil, nil
}

func (r *fakeOrgRepo) SetFrozen(_ context.Context, orgID string, frozen bool, reason, expectedEtag, newEtag string) (*resourcemanagerv1.Organization, string, error) {
	org, ok := r.orgs[orgID]
	if !ok || org.GetDeleteTime() != nil {
		return nil, "", biz.ErrNotFound
	}
	if expectedEtag != "" && org.GetEtag() != expectedEtag {
		return nil, "", biz.ErrEtagMismatch
	}
	prevReason := org.GetFreezeReason()
	if frozen {
		if org.GetState() != resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE {
			return nil, "", biz.ErrInvalidState
		}
		org.State = resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_FROZEN
		org.FreezeReason = reason
	} else {
		if org.GetState() != resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_FROZEN {
			return nil, "", biz.ErrInvalidState
		}
		org.State = resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE
		org.FreezeReason = ""
	}
	org.Etag = newEtag
	return proto.Clone(org).(*resourcemanagerv1.Organization), prevReason, nil
}

type fakeProjectRepo struct {
	projects       map[string]*resourcemanagerv1.Project
	hardDeletedIDs []string
}

func newFakeProjectRepo() *fakeProjectRepo {
	return &fakeProjectRepo{
		projects: make(map[string]*resourcemanagerv1.Project),
	}
}

func (r *fakeProjectRepo) Create(_ context.Context, _ string, proj *resourcemanagerv1.Project) (*resourcemanagerv1.Project, error) {
	copied := proto.Clone(proj).(*resourcemanagerv1.Project)
	r.projects[copied.GetProjectId()] = copied
	return proto.Clone(copied).(*resourcemanagerv1.Project), nil
}

func (r *fakeProjectRepo) HardDelete(_ context.Context, projectID string) error {
	r.hardDeletedIDs = append(r.hardDeletedIDs, projectID)
	delete(r.projects, projectID)
	return nil
}

func (r *fakeProjectRepo) HasAnyInOrganization(_ context.Context, orgID string, projectIDs []string, includeDeleted bool) (bool, error) {
	orgName := resourcemanagerv1.NewOrganizationName(orgID).MustFormat()
	for _, pid := range projectIDs {
		p, ok := r.projects[pid]
		if !ok || p.GetParent() != orgName {
			continue
		}
		if !includeDeleted && p.GetDeleteTime() != nil {
			continue
		}
		return true, nil
	}
	return false, nil
}

func (r *fakeProjectRepo) Get(_ context.Context, projectID string, includeDeleted bool) (*resourcemanagerv1.Project, error) {
	proj, ok := r.projects[projectID]
	if !ok {
		return nil, biz.ErrNotFound
	}
	if !includeDeleted && proj.GetDeleteTime() != nil {
		return nil, biz.ErrNotFound
	}
	return proto.Clone(proj).(*resourcemanagerv1.Project), nil
}

func (r *fakeProjectRepo) ListByOrganization(context.Context, string, corecrud.ListQuery, []string, []string, bool) (corecrud.ListResult[*resourcemanagerv1.Project], error) {
	return corecrud.ListResult[*resourcemanagerv1.Project]{}, nil
}

func (r *fakeProjectRepo) Update(context.Context, string, corecrud.PreparedUpdate[*resourcemanagerv1.Project], string) (*resourcemanagerv1.Project, error) {
	return nil, nil
}

func (r *fakeProjectRepo) SoftDelete(_ context.Context, projectID, expectedEtag, newEtag string) (*resourcemanagerv1.Project, error) {
	p, ok := r.projects[projectID]
	if !ok || p.GetDeleteTime() != nil {
		return nil, biz.ErrNotFound
	}
	if expectedEtag != "" && p.GetEtag() != expectedEtag {
		return nil, biz.ErrEtagMismatch
	}
	p.State = resourcemanagerv1.ProjectState_PROJECT_STATE_DELETED
	p.DeleteTime = timestamppb.Now()
	p.Etag = newEtag
	return proto.Clone(p).(*resourcemanagerv1.Project), nil
}

func (r *fakeProjectRepo) Undelete(_ context.Context, projectID, expectedEtag, newEtag string) (*resourcemanagerv1.Project, error) {
	p, ok := r.projects[projectID]
	if !ok {
		return nil, biz.ErrNotFound
	}
	if p.GetDeleteTime() == nil {
		return nil, biz.ErrInvalidState
	}
	if expectedEtag != "" && p.GetEtag() != expectedEtag {
		return nil, biz.ErrEtagMismatch
	}
	p.State = resourcemanagerv1.ProjectState_PROJECT_STATE_ACTIVE
	p.DeleteTime = nil
	p.Etag = newEtag
	return proto.Clone(p).(*resourcemanagerv1.Project), nil
}

type fakeServiceAccountRepo struct {
	accounts       map[string]*resourcemanagerv1.ServiceAccount
	hardDeletedIDs []string
	setStateErr    error
}

func newFakeServiceAccountRepo() *fakeServiceAccountRepo {
	return &fakeServiceAccountRepo{
		accounts: make(map[string]*resourcemanagerv1.ServiceAccount),
	}
}

func (r *fakeServiceAccountRepo) Create(_ context.Context, _, _ string, sa *resourcemanagerv1.ServiceAccount) (*resourcemanagerv1.ServiceAccount, error) {
	copied := proto.Clone(sa).(*resourcemanagerv1.ServiceAccount)
	r.accounts[copied.GetServiceAccountId()] = copied
	return proto.Clone(copied).(*resourcemanagerv1.ServiceAccount), nil
}

func (r *fakeServiceAccountRepo) Get(_ context.Context, projectID, saID string) (*resourcemanagerv1.ServiceAccount, error) {
	sa, ok := r.accounts[saID]
	if !ok || sa.GetParent() != resourcemanagerv1.NewProjectName(projectID).MustFormat() {
		return nil, biz.ErrNotFound
	}
	return proto.Clone(sa).(*resourcemanagerv1.ServiceAccount), nil
}

func (r *fakeServiceAccountRepo) ListByIDs(_ context.Context, saIDs []string) ([]*resourcemanagerv1.ServiceAccount, error) {
	var out []*resourcemanagerv1.ServiceAccount
	for _, id := range saIDs {
		if sa, ok := r.accounts[id]; ok {
			out = append(out, proto.Clone(sa).(*resourcemanagerv1.ServiceAccount))
		}
	}
	return out, nil
}

func (r *fakeServiceAccountRepo) ListByProject(context.Context, string, corecrud.ListQuery) (corecrud.ListResult[*resourcemanagerv1.ServiceAccount], error) {
	return corecrud.ListResult[*resourcemanagerv1.ServiceAccount]{}, nil
}

func (r *fakeServiceAccountRepo) ListActiveByProject(_ context.Context, projectID string) ([]*resourcemanagerv1.ServiceAccount, error) {
	parent := resourcemanagerv1.NewProjectName(projectID).MustFormat()
	var out []*resourcemanagerv1.ServiceAccount
	for _, sa := range r.accounts {
		if sa.GetParent() == parent && sa.GetState() == resourcemanagerv1.ServiceAccountState_SERVICE_ACCOUNT_STATE_ACTIVE {
			out = append(out, proto.Clone(sa).(*resourcemanagerv1.ServiceAccount))
		}
	}
	slices.SortFunc(out, func(a, b *resourcemanagerv1.ServiceAccount) int {
		return strings.Compare(a.GetServiceAccountId(), b.GetServiceAccountId())
	})
	return out, nil
}

func (r *fakeServiceAccountRepo) Update(context.Context, string, string, corecrud.PreparedUpdate[*resourcemanagerv1.ServiceAccount], string) (*resourcemanagerv1.ServiceAccount, error) {
	return nil, nil
}

func (r *fakeServiceAccountRepo) SetState(_ context.Context, projectID, saID string, state resourcemanagerv1.ServiceAccountState, expectedEtag, newEtag string) (*resourcemanagerv1.ServiceAccount, error) {
	if r.setStateErr != nil {
		return nil, r.setStateErr
	}
	sa, ok := r.accounts[saID]
	if !ok || sa.GetParent() != resourcemanagerv1.NewProjectName(projectID).MustFormat() {
		return nil, biz.ErrNotFound
	}
	if expectedEtag != "" && sa.GetEtag() != expectedEtag {
		return nil, biz.ErrEtagMismatch
	}
	sa.State = state
	sa.Etag = newEtag
	return proto.Clone(sa).(*resourcemanagerv1.ServiceAccount), nil
}

func (r *fakeServiceAccountRepo) HardDelete(_ context.Context, saID string) error {
	r.hardDeletedIDs = append(r.hardDeletedIDs, saID)
	delete(r.accounts, saID)
	return nil
}

func (r *fakeServiceAccountRepo) HardDeleteWithBindings(_ context.Context, projectID, saID, _ string) ([]string, error) {
	if _, err := r.Get(context.Background(), projectID, saID); err != nil {
		return nil, err
	}
	delete(r.accounts, saID)
	return nil, nil
}

type fakeIdentityOAuthRepo struct {
	identityv1.OAuthClientServiceClient
	registerErr     error
	failDisableName string
	failEnableName  string
	disabledNames   []string
	enabledNames    []string
	clientStatuses  map[string]identityv1.ClientStatus
}

func newFakeIdentityOAuthRepo() *fakeIdentityOAuthRepo {
	return &fakeIdentityOAuthRepo{
		clientStatuses: make(map[string]identityv1.ClientStatus),
	}
}

func (r *fakeIdentityOAuthRepo) RegisterOAuthClient(_ context.Context, req *identityv1.RegisterOAuthClientRequest, _ ...grpc.CallOption) (*identityv1.RegisterOAuthClientResponse, error) {
	if r.registerErr != nil {
		return nil, r.registerErr
	}
	name := identityv1.NewOAuthClientName(req.GetOauthClientId()).MustFormat()
	r.clientStatuses[name] = identityv1.ClientStatus_CLIENT_STATUS_ACTIVE
	return &identityv1.RegisterOAuthClientResponse{
		Client: &identityv1.OAuthClient{Name: name, ClientId: req.GetOauthClientId()},
	}, nil
}

func (r *fakeIdentityOAuthRepo) GetOAuthClient(_ context.Context, req *identityv1.GetOAuthClientRequest, _ ...grpc.CallOption) (*identityv1.OAuthClient, error) {
	return &identityv1.OAuthClient{Name: req.GetName()}, nil
}

func (r *fakeIdentityOAuthRepo) DisableOAuthClient(_ context.Context, req *identityv1.DisableOAuthClientRequest, _ ...grpc.CallOption) (*identityv1.OAuthClient, error) {
	if r.failDisableName == req.GetName() {
		return nil, errors.New("identity disable failed")
	}
	r.disabledNames = append(r.disabledNames, req.GetName())
	r.clientStatuses[req.GetName()] = identityv1.ClientStatus_CLIENT_STATUS_DISABLED
	return &identityv1.OAuthClient{Name: req.GetName(), Status: identityv1.ClientStatus_CLIENT_STATUS_DISABLED}, nil
}

func (r *fakeIdentityOAuthRepo) EnableOAuthClient(_ context.Context, req *identityv1.EnableOAuthClientRequest, _ ...grpc.CallOption) (*identityv1.OAuthClient, error) {
	if r.failEnableName == req.GetName() {
		return nil, errors.New("identity enable failed")
	}
	r.enabledNames = append(r.enabledNames, req.GetName())
	r.clientStatuses[req.GetName()] = identityv1.ClientStatus_CLIENT_STATUS_ACTIVE
	return &identityv1.OAuthClient{Name: req.GetName(), Status: identityv1.ClientStatus_CLIENT_STATUS_ACTIVE}, nil
}

func (r *fakeIdentityOAuthRepo) DeleteOAuthClient(_ context.Context, req *identityv1.DeleteOAuthClientRequest, _ ...grpc.CallOption) (*emptypb.Empty, error) {
	delete(r.clientStatuses, req.GetName())
	return &emptypb.Empty{}, nil
}

func (r *fakeIdentityOAuthRepo) CreateOAuthClientSecret(_ context.Context, req *identityv1.CreateOAuthClientSecretRequest, _ ...grpc.CallOption) (*identityv1.CreateOAuthClientSecretResponse, error) {
	return &identityv1.CreateOAuthClientSecretResponse{
		Secret: &identityv1.OAuthClientSecret{
			SecretId:     "sec-1",
			Name:         req.GetSecretName(),
			SecretPrefix: "plt_sec",
			CreateTime:   timestamppb.Now(),
		},
		SecretValue: "plaintext-secret-value",
	}, nil
}

func (r *fakeIdentityOAuthRepo) DeleteOAuthClientSecret(_ context.Context, _ *identityv1.DeleteOAuthClientSecretRequest, _ ...grpc.CallOption) (*emptypb.Empty, error) {
	return &emptypb.Empty{}, nil
}

type fakeIdentityUserClient struct {
	identityv1.UserServiceClient
	users   map[string]*identityv1.User
	listErr error
}

func newFakeIdentityUserClient() *fakeIdentityUserClient {
	return &fakeIdentityUserClient{
		users: make(map[string]*identityv1.User),
	}
}

func (c *fakeIdentityUserClient) ListUsers(_ context.Context, req *identityv1.ListUsersRequest, _ ...grpc.CallOption) (*identityv1.ListUsersResponse, error) {
	if c.listErr != nil {
		return nil, c.listErr
	}
	filter := req.GetFilter()
	var matched []*identityv1.User
	for _, u := range c.users {
		if !req.GetShowDeleted() && u.GetDeleteTime() != nil {
			continue
		}
		if strings.HasPrefix(filter, "email = ") {
			target := strings.Trim(strings.TrimPrefix(filter, "email = "), `"`)
			if strings.EqualFold(u.GetEmail(), target) {
				matched = append(matched, proto.CloneOf(u))
			}
			continue
		}
		if strings.Contains(filter, `"`+u.GetUserId()+`"`) {
			matched = append(matched, proto.CloneOf(u))
		}
	}
	return &identityv1.ListUsersResponse{Users: matched}, nil
}

type orgMemberKey struct {
	orgID  string
	userID string
}

type projMemberKey struct {
	projectID string
	actorType resourcemanagerv1.MemberActorType
	actorID   string
}

type fakeMembershipRepo struct {
	orgMembers        map[orgMemberKey]resourcemanagerv1.OrganizationRole
	projMembers       map[projMemberKey][]resourcemanagerv1.ProjectRole
	projectOrg        map[string]string
	restoreCalls      int
	lastRestoredOrg   string
	lastRestoredUser  string
	lastRestoredRole  resourcemanagerv1.OrganizationRole
	lastRestoredProjs []biz.RemovedProjectBinding
}

func newFakeMembershipRepo() *fakeMembershipRepo {
	return &fakeMembershipRepo{
		orgMembers:  make(map[orgMemberKey]resourcemanagerv1.OrganizationRole),
		projMembers: make(map[projMemberKey][]resourcemanagerv1.ProjectRole),
		projectOrg:  make(map[string]string),
	}
}

func (r *fakeMembershipRepo) ListOrganizationMembers(_ context.Context, orgID string, query corecrud.ListQuery) (corecrud.ListResult[*resourcemanagerv1.OrganizationMember], error) {
	var items []*resourcemanagerv1.OrganizationMember
	for k, role := range r.orgMembers {
		if k.orgID == orgID {
			items = append(items, &resourcemanagerv1.OrganizationMember{
				Name:         resourcemanagerv1.NewOrganizationMemberName(orgID, k.userID).MustFormat(),
				Organization: resourcemanagerv1.NewOrganizationName(orgID).MustFormat(),
				UserId:       proto.String(k.userID),
				Role:         role.Enum(),
			})
		}
	}
	slices.SortFunc(items, func(a, b *resourcemanagerv1.OrganizationMember) int {
		return strings.Compare(a.GetUserId(), b.GetUserId())
	})
	return corecrud.NewListResult(query, items, "", nil)
}

func (r *fakeMembershipRepo) GetOrganizationMember(_ context.Context, orgID, userID string) (*resourcemanagerv1.OrganizationMember, error) {
	role, ok := r.orgMembers[orgMemberKey{orgID: orgID, userID: userID}]
	if !ok {
		return nil, biz.ErrNotFound
	}
	return &resourcemanagerv1.OrganizationMember{
		Name:         resourcemanagerv1.NewOrganizationMemberName(orgID, userID).MustFormat(),
		Organization: resourcemanagerv1.NewOrganizationName(orgID).MustFormat(),
		UserId:       proto.String(userID),
		Role:         role.Enum(),
	}, nil
}

func (r *fakeMembershipRepo) AddOrganizationMember(_ context.Context, orgID, userID string, role resourcemanagerv1.OrganizationRole) (*resourcemanagerv1.OrganizationMember, error) {
	k := orgMemberKey{orgID: orgID, userID: userID}
	if _, exists := r.orgMembers[k]; exists {
		return nil, biz.ErrAlreadyExists
	}
	r.orgMembers[k] = role
	return r.GetOrganizationMember(context.Background(), orgID, userID)
}

func (r *fakeMembershipRepo) UpdateOrganizationMemberRole(_ context.Context, orgID, userID string, role resourcemanagerv1.OrganizationRole) (*resourcemanagerv1.OrganizationMember, resourcemanagerv1.OrganizationRole, error) {
	k := orgMemberKey{orgID: orgID, userID: userID}
	prev, ok := r.orgMembers[k]
	if !ok {
		return nil, resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_UNSPECIFIED, biz.ErrNotFound
	}
	r.orgMembers[k] = role
	updated, err := r.GetOrganizationMember(context.Background(), orgID, userID)
	return updated, prev, err
}

func (r *fakeMembershipRepo) RemoveOrganizationMember(_ context.Context, orgID, userID string) (resourcemanagerv1.OrganizationRole, []biz.RemovedProjectBinding, error) {
	k := orgMemberKey{orgID: orgID, userID: userID}
	prev, ok := r.orgMembers[k]
	if !ok {
		return resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_UNSPECIFIED, nil, biz.ErrNotFound
	}
	delete(r.orgMembers, k)
	var removed []biz.RemovedProjectBinding
	for pk, pRoles := range maps.Clone(r.projMembers) {
		if pk.actorType == resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_HUMAN &&
			pk.actorID == userID &&
			r.projectOrg[pk.projectID] == orgID {
			removed = append(removed, biz.RemovedProjectBinding{
				ProjectID: pk.projectID,
				Roles:     slices.Clone(pRoles),
			})
			delete(r.projMembers, pk)
		}
	}
	slices.SortFunc(removed, func(a, b biz.RemovedProjectBinding) int {
		return strings.Compare(a.ProjectID, b.ProjectID)
	})
	return prev, removed, nil
}

func (r *fakeMembershipRepo) RestoreOrganizationMember(_ context.Context, orgID, userID string, role resourcemanagerv1.OrganizationRole, projects []biz.RemovedProjectBinding) error {
	r.restoreCalls++
	r.lastRestoredOrg = orgID
	r.lastRestoredUser = userID
	r.lastRestoredRole = role
	r.lastRestoredProjs = slices.Clone(projects)
	r.orgMembers[orgMemberKey{orgID: orgID, userID: userID}] = role
	for _, p := range projects {
		r.projMembers[projMemberKey{
			projectID: p.ProjectID,
			actorType: resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_HUMAN,
			actorID:   userID,
		}] = slices.Clone(p.Roles)
		r.projectOrg[p.ProjectID] = orgID
	}
	return nil
}

func (r *fakeMembershipRepo) ListProjectMembers(_ context.Context, projectID string, query corecrud.ListQuery) (corecrud.ListResult[*resourcemanagerv1.ProjectMember], error) {
	var items []*resourcemanagerv1.ProjectMember
	for k, roles := range r.projMembers {
		if k.projectID == projectID {
			seg, err := biz.FormatProjectMemberID(k.actorType, k.actorID)
			if err != nil {
				return corecrud.ListResult[*resourcemanagerv1.ProjectMember]{}, err
			}
			items = append(items, &resourcemanagerv1.ProjectMember{
				Name:      resourcemanagerv1.NewProjectMemberName(projectID, seg).MustFormat(),
				Project:   resourcemanagerv1.NewProjectName(projectID).MustFormat(),
				ActorType: k.actorType.Enum(),
				ActorId:   proto.String(k.actorID),
				Roles:     slices.Clone(roles),
			})
		}
	}
	slices.SortFunc(items, func(a, b *resourcemanagerv1.ProjectMember) int {
		return strings.Compare(a.GetName(), b.GetName())
	})
	return corecrud.NewListResult(query, items, "", nil)
}

func (r *fakeMembershipRepo) AddProjectMember(_ context.Context, orgID, projectID string, actorType resourcemanagerv1.MemberActorType, actorID string, roles []resourcemanagerv1.ProjectRole) (*resourcemanagerv1.ProjectMember, error) {
	if actorType == resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_HUMAN {
		if _, ok := r.orgMembers[orgMemberKey{orgID: orgID, userID: actorID}]; !ok {
			return nil, biz.ErrNotOrganizationMember
		}
	}
	k := projMemberKey{projectID: projectID, actorType: actorType, actorID: actorID}
	if _, exists := r.projMembers[k]; exists {
		return nil, biz.ErrAlreadyExists
	}
	r.projMembers[k] = slices.Clone(roles)
	r.projectOrg[projectID] = orgID
	seg, err := biz.FormatProjectMemberID(actorType, actorID)
	if err != nil {
		return nil, err
	}
	return &resourcemanagerv1.ProjectMember{
		Name:      resourcemanagerv1.NewProjectMemberName(projectID, seg).MustFormat(),
		Project:   resourcemanagerv1.NewProjectName(projectID).MustFormat(),
		ActorType: actorType.Enum(),
		ActorId:   proto.String(actorID),
		Roles:     slices.Clone(roles),
	}, nil
}

func (r *fakeMembershipRepo) UpdateProjectMemberRoles(_ context.Context, projectID string, actorType resourcemanagerv1.MemberActorType, actorID string, roles []resourcemanagerv1.ProjectRole) (*resourcemanagerv1.ProjectMember, []resourcemanagerv1.ProjectRole, error) {
	k := projMemberKey{projectID: projectID, actorType: actorType, actorID: actorID}
	prev, ok := r.projMembers[k]
	if !ok {
		return nil, nil, biz.ErrNotFound
	}
	r.projMembers[k] = slices.Clone(roles)
	seg, err := biz.FormatProjectMemberID(actorType, actorID)
	if err != nil {
		return nil, nil, err
	}
	return &resourcemanagerv1.ProjectMember{
		Name:      resourcemanagerv1.NewProjectMemberName(projectID, seg).MustFormat(),
		Project:   resourcemanagerv1.NewProjectName(projectID).MustFormat(),
		ActorType: actorType.Enum(),
		ActorId:   proto.String(actorID),
		Roles:     slices.Clone(roles),
	}, slices.Clone(prev), nil
}

func (r *fakeMembershipRepo) RemoveProjectMember(_ context.Context, projectID string, actorType resourcemanagerv1.MemberActorType, actorID string) ([]resourcemanagerv1.ProjectRole, error) {
	k := projMemberKey{projectID: projectID, actorType: actorType, actorID: actorID}
	prev, ok := r.projMembers[k]
	if !ok {
		return nil, biz.ErrNotFound
	}
	delete(r.projMembers, k)
	return slices.Clone(prev), nil
}
