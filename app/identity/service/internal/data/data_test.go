package data

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"entgo.io/ent/dialect/sql"
	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	redispb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/redis/v1"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/biz"
	entmodel "github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent/user"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/oidc/cimd"
	corecrud "github.com/Servora-Kit/plateau/crud"
	"github.com/Servora-Kit/plateau/security/password"
	_ "github.com/mattn/go-sqlite3"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

func newTestEntClient(t *testing.T) *entmodel.Client {
	t.Helper()

	driver, err := sql.Open("sqlite3", fmt.Sprintf("file:%s?mode=memory&cache=shared&_fk=1", t.Name()))
	if err != nil {
		t.Fatalf("open SQLite driver: %v", err)
	}
	client, cleanup, err := NewDBClient(driver)
	if err != nil {
		t.Fatalf("create test schema: %v", err)
	}
	t.Cleanup(cleanup)
	return client
}

func newTestData(t *testing.T, client *entmodel.Client) *Data {
	t.Helper()
	resolver, err := cimd.NewResolver(cimd.WithEnabled(false))
	if err != nil {
		t.Fatalf("create test CIMD resolver: %v", err)
	}
	return &Data{ent: client, cimd: resolver}
}

func TestSchemaCreateIsIdempotentAndNonDestructive(t *testing.T) {

	client := newTestEntClient(t)
	ctx := t.Context()
	if _, err := client.User.Create().SetID("schema-user").SetEtag("etag-1").Save(ctx); err != nil {
		t.Fatalf("create user: %v", err)
	}
	if err := client.Schema.Create(ctx); err != nil {
		t.Fatalf("repeat schema creation: %v", err)
	}
	if _, err := client.User.Get(ctx, "schema-user"); err != nil {
		t.Fatalf("user disappeared after repeated schema creation: %v", err)
	}
}

func TestNewDBClientClosesDriverWhenMigrationFails(t *testing.T) {

	driver, err := sql.Open("sqlite3", fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name()))
	if err != nil {
		t.Fatalf("open SQLite driver: %v", err)
	}
	if err := driver.Close(); err != nil {
		t.Fatalf("close SQLite driver: %v", err)
	}

	client, cleanup, err := NewDBClient(driver)
	if err == nil {
		if cleanup != nil {
			cleanup()
		}
		t.Fatal("NewDBClient() error = nil, want migration failure")
	}
	if client != nil || cleanup != nil {
		t.Fatalf("NewDBClient() returned client=%t cleanup=%t after failure", client != nil, cleanup != nil)
	}
}

func TestInTxCommitsRollsBackAndSupportsConditionalUpdate(t *testing.T) {

	client := newTestEntClient(t)
	data := newTestData(t, client)
	ctx := t.Context()

	rollbackErr := errors.New("rollback transaction")
	err := inTx(ctx, data.ent, func(tx *entmodel.Tx) error {
		if _, err := tx.User.Create().SetID("rolled-back-user").SetEtag("etag-1").Save(ctx); err != nil {
			return err
		}
		return rollbackErr
	})
	if !errors.Is(err, rollbackErr) {
		t.Fatalf("InTx() error = %v, want rollback error", err)
	}
	if _, err := client.User.Get(ctx, "rolled-back-user"); !entmodel.IsNotFound(err) {
		t.Fatalf("rolled-back user lookup error = %v, want not found", err)
	}

	if err := inTx(ctx, data.ent, func(tx *entmodel.Tx) error {
		_, err := tx.User.Create().SetID("committed-user").SetEtag("etag-1").Save(ctx)
		return err
	}); err != nil {
		t.Fatalf("commit transaction: %v", err)
	}

	updated, err := client.User.Update().
		Where(user.IDEQ("committed-user"), user.EtagEQ("etag-1")).
		SetStatus("active").
		SetEtag("etag-2").
		Save(ctx)
	if err != nil {
		t.Fatalf("conditional update: %v", err)
	}
	if updated != 1 {
		t.Fatalf("conditional update count = %d, want 1", updated)
	}
	stale, err := client.User.Update().
		Where(user.IDEQ("committed-user"), user.EtagEQ("etag-1")).
		SetStatus("disabled").
		Save(ctx)
	if err != nil {
		t.Fatalf("stale conditional update: %v", err)
	}
	if stale != 0 {
		t.Fatalf("stale conditional update count = %d, want 0", stale)
	}

	if query := client.User.Query().ForUpdate(); query == nil {
		t.Fatal("generated User query does not expose row locking")
	}
}

func TestNewRedisClientPropagatesPingFailure(t *testing.T) {
	t.Parallel()

	client, cleanup, err := NewRedisClient(&redispb.Redis{
		Addr:         "127.0.0.1:1",
		DialTimeout:  durationpb.New(20 * time.Millisecond),
		ReadTimeout:  durationpb.New(20 * time.Millisecond),
		WriteTimeout: durationpb.New(20 * time.Millisecond),
	})
	if err == nil {
		if cleanup != nil {
			cleanup()
		}
		t.Fatal("NewRedisClient() error = nil, want Ping failure")
	}
	if client != nil || cleanup != nil {
		t.Fatalf("NewRedisClient() returned client=%t cleanup=%t after failure", client != nil, cleanup != nil)
	}
}

func TestInTxRejectsNilFunction(t *testing.T) {
	t.Parallel()

	data := &Data{}
	if err := inTx(context.Background(), data.ent, nil); err == nil {
		t.Fatal("InTx() error = nil, want nil function error")
	}
}

func TestUserAndCredentialRepositoriesCreateAndFind(t *testing.T) {
	client := newTestEntClient(t)
	data := newTestData(t, client)
	users, err := NewUserRepository(data)
	if err != nil {
		t.Fatalf("NewUserRepository() error = %v", err)
	}
	credentials, err := NewCredentialRepository(data)
	if err != nil {
		t.Fatalf("NewCredentialRepository() error = %v", err)
	}
	hash, err := password.Hash("correct horse battery staple")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	email := "Person@Example.com"
	resource := &identityv1.User{
		Name:   "users/01912345-6789-7abc-8def-0123456789ab",
		UserId: "01912345-6789-7abc-8def-0123456789ab",
		Email:  &email,
		Status: identityv1.UserStatus_USER_STATUS_PENDING_EMAIL_VERIFICATION,
	}
	created, err := users.Create(t.Context(), resource, hash, "person@example.com")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.GetStatus() != identityv1.UserStatus_USER_STATUS_PENDING_EMAIL_VERIFICATION || created.GetEmailVerified() {
		t.Fatalf("created user = %#v, want pending and unverified", created)
	}
	found, err := users.FindByEmail(t.Context(), "person@example.com")
	if err != nil {
		t.Fatalf("FindByEmail() error = %v", err)
	}
	if found.GetUserId() != created.GetUserId() || found.GetEmail() != "Person@Example.com" {
		t.Fatalf("FindByEmail() = %#v, want display email and stable ID", found)
	}
	if found.Profile != nil {
		t.Fatalf("FindByEmail().Profile = %#v, want nil when all profile columns are null", found.Profile)
	}
	credential, err := credentials.FindActivePassword(t.Context(), created.GetUserId())
	if err != nil {
		t.Fatalf("FindActivePassword() error = %v", err)
	}
	match, _, err := password.Compare("correct horse battery staple", credential.PasswordHash)
	if err != nil || !match {
		t.Fatalf("stored password hash match=%t error=%v", match, err)
	}
}

func TestUserRepositoryUpdateClearsOnlySelectedProfileFields(t *testing.T) {
	client, _ := newPostgresTestClient(t)
	users, err := NewUserRepository(newTestData(t, client))
	if err != nil {
		t.Fatalf("NewUserRepository() error = %v", err)
	}
	email := "person@example.com"
	created, err := users.Create(t.Context(), &identityv1.User{
		UserId: "01912345-6789-7abc-8def-0123456789ad",
		Email:  &email,
		Profile: &identityv1.UserProfile{
			Name:     proto.String("Person Name"),
			Nickname: proto.String("person"),
		},
	}, "password-hash", email)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	updated, err := users.UpdateUser(
		t.Context(),
		identityv1.NewUserName(created.GetUserId()),
		&identityv1.User{Profile: &identityv1.UserProfile{Name: proto.String("Updated Name")}},
		&fieldmaskpb.FieldMask{Paths: []string{
			identityv1.UserFields.ProfileName.String(),
			identityv1.UserFields.ProfileNickname.String(),
		}},
		created.GetEtag(),
	)
	if err != nil {
		t.Fatalf("UpdateUser() error = %v", err)
	}
	if got := updated.GetProfile().GetName(); got != "Updated Name" {
		t.Fatalf("profile.name = %q, want Updated Name", got)
	}
	if updated.GetProfile().Nickname != nil {
		t.Fatalf("profile.nickname = %q, want absent", updated.GetProfile().GetNickname())
	}

	clearedAll, err := users.UpdateUser(
		t.Context(),
		identityv1.NewUserName(created.GetUserId()),
		&identityv1.User{},
		&fieldmaskpb.FieldMask{Paths: []string{identityv1.UserFields.ProfileName.String()}},
		updated.GetEtag(),
	)
	if err != nil {
		t.Fatalf("UpdateUser(clear all profile fields) error = %v", err)
	}
	if clearedAll.Profile != nil {
		t.Fatalf("clearedAll.Profile = %#v, want nil when all profile fields are cleared", clearedAll.Profile)
	}
}

func TestBootstrapUserCreatorCreatesActiveVerifiedUser(t *testing.T) {
	client := newTestEntClient(t)
	data := newTestData(t, client)
	creator, err := NewInitialUserCreator(data)
	if err != nil {
		t.Fatalf("NewInitialUserCreator() error = %v", err)
	}
	users, err := NewUserRepository(data)
	if err != nil {
		t.Fatalf("NewUserRepository() error = %v", err)
	}

	const userID = "01912345-6789-7abc-8def-0123456789ae"
	if err := creator.CreateInitialUser(t.Context(), userID, "Admin@Example.com", "admin@example.com", "password-hash", time.Unix(1_700_000_000, 0)); err != nil {
		t.Fatalf("CreateInitialUser() error = %v", err)
	}
	admin, err := users.FindByEmail(t.Context(), "admin@example.com")
	if err != nil {
		t.Fatalf("FindByEmail() error = %v", err)
	}
	if admin.GetUserId() != userID || admin.GetStatus() != identityv1.UserStatus_USER_STATUS_ACTIVE || !admin.GetEmailVerified() ||
		len(admin.GetRequiredActions()) != 1 || admin.GetRequiredActions()[0] != identityv1.UserRequiredAction_USER_REQUIRED_ACTION_UPDATE_PASSWORD {
		t.Fatalf("bootstrap admin = %#v", admin)
	}
}

func TestPasswordResetTokenConsumptionReplacesPasswordOnce(t *testing.T) {
	client, _ := newPostgresTestClient(t)
	data := newTestData(t, client)
	users, err := NewUserRepository(data)
	if err != nil {
		t.Fatalf("NewUserRepository() error = %v", err)
	}
	credentials, err := NewCredentialRepository(data)
	if err != nil {
		t.Fatalf("NewCredentialRepository() error = %v", err)
	}
	verificationTokens, err := NewVerificationTokenRepo(data)
	if err != nil {
		t.Fatalf("NewVerificationTokenRepo() error = %v", err)
	}
	resetTokens, err := NewPasswordResetTokenRepository(data)
	if err != nil {
		t.Fatalf("NewPasswordResetTokenRepository() error = %v", err)
	}
	oldHash, err := password.Hash("correct horse battery staple")
	if err != nil {
		t.Fatalf("hash old password: %v", err)
	}
	email := "person@example.com"
	resource := &identityv1.User{UserId: "01912345-6789-7abc-8def-0123456789ac", Email: &email}
	created, err := users.Create(t.Context(), resource, oldHash, email)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	verifyHash := biz.HashOpaqueSecret("verify-token")
	if err := verificationTokens.Create(t.Context(), created.GetUserId(), "", verifyHash, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("Create verification token: %v", err)
	}
	if _, err := verificationTokens.ConsumeAndActivate(t.Context(), verifyHash, time.Now()); err != nil {
		t.Fatalf("ConsumeAndActivate() error = %v", err)
	}
	activeUser, err := users.Get(t.Context(), created.GetUserId())
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	tokenHash := biz.HashOpaqueSecret("reset-token")
	if err := resetTokens.Create(t.Context(), activeUser.GetUserId(), tokenHash, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("Create reset token: %v", err)
	}
	proof, err := resetTokens.Peek(t.Context(), tokenHash, time.Now())
	if err != nil {
		t.Fatalf("Peek() error = %v", err)
	}
	newHash, err := password.Hash("new correct horse battery staple")
	if err != nil {
		t.Fatalf("hash new password: %v", err)
	}
	userID, err := resetTokens.ConsumeAndReplacePassword(t.Context(), *proof, newHash, time.Now())
	if err != nil || userID != created.GetUserId() {
		t.Fatalf("ConsumeAndReplacePassword() user=%q error=%v", userID, err)
	}
	credential, err := credentials.FindActivePassword(t.Context(), userID)
	if err != nil {
		t.Fatalf("FindActivePassword() error = %v", err)
	}
	match, _, err := password.Compare("new correct horse battery staple", credential.PasswordHash)
	if err != nil || !match {
		t.Fatalf("replacement password match=%t error=%v", match, err)
	}
	if _, err := resetTokens.ConsumeAndReplacePassword(t.Context(), *proof, oldHash, time.Now()); !errors.Is(err, biz.ErrInvalidToken) && !errors.Is(err, biz.ErrMutationMiss) {
		t.Fatalf("replay error = %v, want invalid token or conditional mutation miss", err)
	}
}

func TestOAuthClientRepositoryServiceAccountZeroSecretsAndActorTypeFilter(t *testing.T) {
	client := newTestEntClient(t)
	ctx := t.Context()
	d := newTestData(t, client)
	repo, err := NewOAuthClientRepository(d)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

	_, prefSvc, hashSvc, err := biz.NewClientSecret()
	if err != nil {
		t.Fatal(err)
	}
	svcClient, err := repo.Create(ctx, &identityv1.OAuthClient{
		ClientId:                "internal-worker",
		DisplayName:             new("Internal Worker"),
		ApplicationType:         identityv1.ApplicationType_APPLICATION_TYPE_WEB.Enum(),
		TokenEndpointAuthMethod: identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_BASIC.Enum(),
		AllowedGrantTypes:       []string{biz.GrantTypeClientCredentials},
		Audiences:               []string{"identity"},
		ActorType:               identityv1.ClientActorType_CLIENT_ACTOR_TYPE_SERVICE.Enum(),
	}, &identityv1.OAuthClientSecret{
		SecretId: "sec-svc-1", Name: "Default", SecretPrefix: prefSvc,
	}, hashSvc, now)
	if err != nil {
		t.Fatalf("Create(service): %v", err)
	}
	if svcClient.GetActorType() != identityv1.ClientActorType_CLIENT_ACTOR_TYPE_SERVICE || svcClient.SubjectId != nil {
		t.Fatalf("svcClient = %+v", svcClient)
	}

	const saSubject = "01912345-6789-7abc-8def-0123456789ee"
	saClient, err := repo.Create(ctx, &identityv1.OAuthClient{
		ClientId:                "sa_" + saSubject,
		DisplayName:             new("Deployer SA"),
		ApplicationType:         identityv1.ApplicationType_APPLICATION_TYPE_WEB.Enum(),
		TokenEndpointAuthMethod: identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_BASIC.Enum(),
		AllowedGrantTypes:       []string{biz.GrantTypeClientCredentials},
		Audiences:               []string{"https://api.plateau.localhost"},
		ActorType:               identityv1.ClientActorType_CLIENT_ACTOR_TYPE_SERVICE_ACCOUNT.Enum(),
		SubjectId:               new(saSubject),
	}, nil, "", now.Add(time.Minute))
	if err != nil {
		t.Fatalf("Create(service_account, 0 secrets): %v", err)
	}
	if saClient.GetActorType() != identityv1.ClientActorType_CLIENT_ACTOR_TYPE_SERVICE_ACCOUNT ||
		saClient.GetSubjectId() != saSubject ||
		len(saClient.GetSecrets()) != 0 {
		t.Fatalf("saClient = %+v", saClient)
	}

	// Filter by actor_type = CLIENT_ACTOR_TYPE_SERVICE_ACCOUNT and CLIENT_ACTOR_TYPE_SERVICE.
	plan := corecrud.MustBuildResourcePlan[*identityv1.OAuthClient](identityv1.OAuthClientCRUDDescriptor())
	qSA, err := plan.PrepareList(corecrud.ListInput{
		Collection: "oauthClients",
		Filter:     "actor_type = CLIENT_ACTOR_TYPE_SERVICE_ACCOUNT",
	})
	if err != nil {
		t.Fatal(err)
	}
	resSA, err := repo.List(ctx, qSA)
	if err != nil || len(resSA.Items()) != 1 || resSA.Items()[0].GetClientId() != "sa_"+saSubject {
		t.Fatalf("List(SERVICE_ACCOUNT) = (%+v, %v)", resSA.Items(), err)
	}

	qSvc, err := plan.PrepareList(corecrud.ListInput{
		Collection: "oauthClients",
		Filter:     "actor_type = CLIENT_ACTOR_TYPE_SERVICE",
	})
	if err != nil {
		t.Fatal(err)
	}
	resSvc, err := repo.List(ctx, qSvc)
	if err != nil || len(resSvc.Items()) != 1 || resSvc.Items()[0].GetClientId() != "internal-worker" {
		t.Fatalf("List(SERVICE) = (%+v, %v)", resSvc.Items(), err)
	}

	gotSA, err := repo.Get(ctx, "sa_"+saSubject)
	if err != nil || gotSA.GetActorType() != identityv1.ClientActorType_CLIENT_ACTOR_TYPE_SERVICE_ACCOUNT || gotSA.GetSubjectId() != saSubject || len(gotSA.GetSecrets()) != 0 {
		t.Fatalf("Get(SA) = (%+v, %v)", gotSA, err)
	}
}
