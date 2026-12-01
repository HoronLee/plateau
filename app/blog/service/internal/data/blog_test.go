package data_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	blogauthv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/auth/v1"
	blogcategoryv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/category/v1"
	blogconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/conf/v1"
	blogpostv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/post/v1"
	blogprofilev1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/profile/v1"
	blogsitev1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/site/v1"
	blogtagv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/tag/v1"
	userpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/user/v1"
	securityerrorspb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/errors/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent/enttest"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/service"
	corecrud "github.com/Servora-Kit/plateau/crud"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	_ "github.com/mattn/go-sqlite3"
	fgaclient "github.com/openfga/go-sdk/client"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

type memFGATuple struct {
	User     string `json:"user"`
	Relation string `json:"relation"`
	Object   string `json:"object"`
}

type fakeOpenFGA struct {
	mu     sync.Mutex
	tuples []memFGATuple
}

func newFakeOpenFGAServer(t *testing.T) (*fakeOpenFGA, *fgaclient.OpenFgaClient) {
	t.Helper()
	store := &fakeOpenFGA{
		tuples: []memFGATuple{
			{User: "user:platform-admin", Relation: "admin", Object: "admin:global"},
			{User: "admin:global#admin", Relation: "admin", Object: "blog:default"},
		},
	}

	hasDirect := func(user, rel, obj string) bool {
		for _, tp := range store.tuples {
			if tp.User == user && tp.Relation == rel && tp.Object == obj {
				return true
			}
		}
		return false
	}
	isSiteAdmin := func(user, siteObj string) bool {
		if hasDirect(user, "admin", siteObj) {
			return true
		}
		if hasDirect("admin:global#admin", "admin", siteObj) && hasDirect(user, "admin", "admin:global") {
			return true
		}
		return false
	}
	evalCheck := func(user, rel, obj string) bool {
		store.mu.Lock()
		defer store.mu.Unlock()
		switch {
		case strings.HasPrefix(obj, "blog:"):
			if rel == "admin" {
				return isSiteAdmin(user, obj)
			}
			if rel == "author" {
				return hasDirect(user, "author", obj) || isSiteAdmin(user, obj)
			}
		case strings.HasPrefix(obj, "blog_post:"):
			if rel == "can_manage" {
				if hasDirect(user, "owner", obj) {
					return true
				}
				for _, tp := range store.tuples {
					if tp.Object == obj && tp.Relation == "site" && isSiteAdmin(user, tp.User) {
						return true
					}
				}
			}
		}
		return false
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/check"):
			var body struct {
				TupleKey memFGATuple `json:"tuple_key"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			allowed := evalCheck(body.TupleKey.User, body.TupleKey.Relation, body.TupleKey.Object)
			_ = json.NewEncoder(w).Encode(map[string]any{"allowed": allowed})
		case strings.HasSuffix(r.URL.Path, "/read"):
			var body struct {
				TupleKey memFGATuple `json:"tuple_key"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			store.mu.Lock()
			var out []map[string]any
			for _, tp := range store.tuples {
				if body.TupleKey.Object == "" || tp.Object == body.TupleKey.Object {
					out = append(out, map[string]any{
						"key":       tp,
						"timestamp": "2026-11-30T00:00:00Z",
					})
				}
			}
			store.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"tuples": out, "continuation_token": ""})
		case strings.HasSuffix(r.URL.Path, "/write"):
			var body struct {
				Writes struct {
					TupleKeys []memFGATuple `json:"tuple_keys"`
				} `json:"writes"`
				Deletes struct {
					TupleKeys []memFGATuple `json:"tuple_keys"`
				} `json:"deletes"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			store.mu.Lock()
			for _, del := range body.Deletes.TupleKeys {
				filtered := store.tuples[:0]
				for _, tp := range store.tuples {
					if tp.User == del.User && tp.Relation == del.Relation && tp.Object == del.Object {
						continue
					}
					filtered = append(filtered, tp)
				}
				store.tuples = filtered
			}
			for _, wr := range body.Writes.TupleKeys {
				if !hasDirect(wr.User, wr.Relation, wr.Object) {
					store.tuples = append(store.tuples, wr)
				}
			}
			store.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	cli, err := fgaclient.NewSdkClient(&fgaclient.ClientConfiguration{
		ApiUrl:  srv.URL,
		StoreId: "01HVMMBCMGZNT3SED4Z17ECXCA",
	})
	if err != nil {
		t.Fatalf("NewSdkClient: %v", err)
	}
	return store, cli
}

func TestBlogEndToEndFlow(t *testing.T) {
	ctx := t.Context()
	entClient := enttest.Open(t, "sqlite3", "file:blog_test?mode=memory&cache=shared&_fk=1")
	t.Cleanup(func() { _ = entClient.Close() })

	_, fgaCli := newFakeOpenFGAServer(t)
	authorizer, err := openfga.NewDefault(fgaCli)
	if err != nil {
		t.Fatalf("openfga.NewDefault: %v", err)
	}

	d, err := data.NewData(entClient, fgaCli, nil, nil)
	if err != nil {
		t.Fatalf("NewData: %v", err)
	}
	profileRepo, err := data.NewProfileRepo(d)
	if err != nil {
		t.Fatalf("NewProfileRepo: %v", err)
	}
	roleRepo, err := data.NewRoleRepo(d)
	if err != nil {
		t.Fatalf("NewRoleRepo: %v", err)
	}
	siteRepo, err := data.NewSiteRepo(d)
	if err != nil {
		t.Fatalf("NewSiteRepo: %v", err)
	}
	catRepo, err := data.NewCategoryRepo(d)
	if err != nil {
		t.Fatalf("NewCategoryRepo: %v", err)
	}
	tagRepo, err := data.NewTagRepo(d)
	if err != nil {
		t.Fatalf("NewTagRepo: %v", err)
	}
	postRepo, err := data.NewPostRepo(d)
	if err != nil {
		t.Fatalf("NewPostRepo: %v", err)
	}
	searchRepo, err := data.NewPostSearchRepo(d, postRepo)
	if err != nil {
		t.Fatalf("NewPostSearchRepo: %v", err)
	}

	cfg := &blogconfpb.Blog{}
	profileUC, _ := biz.NewProfileUsecase(cfg, profileRepo, roleRepo)
	authUC, _ := biz.NewAuthUsecase(cfg, profileUC, authorizer)
	siteUC, _ := biz.NewSiteUsecase(cfg, siteRepo, profileRepo, roleRepo)
	catUC, _ := biz.NewCategoryUsecase(catRepo)
	tagUC, _ := biz.NewTagUsecase(tagRepo)
	postUC, _ := biz.NewPostUsecase(cfg, postRepo, roleRepo, searchRepo, authorizer, nil)

	siteSvc, err := service.NewSiteService(siteUC)
	if err != nil {
		t.Fatalf("NewSiteService: %v", err)
	}
	catSvc, err := service.NewCategoryService(catUC)
	if err != nil {
		t.Fatalf("NewCategoryService: %v", err)
	}
	tagSvc, err := service.NewTagService(tagUC)
	if err != nil {
		t.Fatalf("NewTagService: %v", err)
	}
	postSvc, err := service.NewPostService(postUC)
	if err != nil {
		t.Fatalf("NewPostService: %v", err)
	}

	adminNick := "Platform Admin"
	aliceNick := "Alice Writer"
	bobNick := "Bob Writer"
	for _, item := range []struct{ id, nick string }{
		{"platform-admin", adminNick},
		{"alice", aliceNick},
		{"bob", bobNick},
	} {
		nick := item.nick
		if _, err := authUC.SyncLoginUser(ctx, &userpb.User{
			UserId:  item.id,
			Profile: &userpb.UserProfile{Nickname: &nick},
		}); err != nil {
			t.Fatalf("sync %s: %v", item.id, err)
		}
	}

	adminCtx := security.WithActor(ctx, security.Actor{Type: security.ActorTypeHuman, ID: "platform-admin"})
	aliceCtx := security.WithActor(ctx, security.Actor{Type: security.ActorTypeHuman, ID: "alice"})
	bobCtx := security.WithActor(ctx, security.Actor{Type: security.ActorTypeHuman, ID: "bob"})

	// Verify self-demotion protection and admin:global#admin filtering.
	if _, err := siteSvc.UpdateSiteUserRole(adminCtx, &blogsitev1.UpdateSiteUserRoleRequest{
		UserId: "platform-admin",
		Role:   blogauthv1.BlogRole_BLOG_ROLE_READER,
	}); !blogsitev1.IsSiteErrorReasonSelfDemotionForbidden(err) {
		t.Fatalf("self demotion got %v, want SELF_DEMOTION_FORBIDDEN", err)
	}

	usersResp, err := siteSvc.ListSiteUsers(adminCtx, &blogsitev1.ListSiteUsersRequest{})
	if err != nil || len(usersResp.GetUsers()) != 3 {
		t.Fatalf("ListSiteUsers got (%v, %v), want 3 human profiles without userset pseudo-rows", usersResp, err)
	}

	// Grant Alice and Bob author roles.
	for _, uid := range []string{"alice", "bob"} {
		if _, err := siteSvc.UpdateSiteUserRole(adminCtx, &blogsitev1.UpdateSiteUserRoleRequest{
			UserId: uid,
			Role:   blogauthv1.BlogRole_BLOG_ROLE_AUTHOR,
		}); err != nil {
			t.Fatalf("grant author to %s: %v", uid, err)
		}
	}

	// Persona override and ClearHelper fallback verification via ResourcePlan.
	profilePlan := corecrud.MustBuildResourcePlan[*blogprofilev1.Profile](blogprofilev1.ProfileCRUDDescriptor())
	customName := "Alice PenName"
	prepSet, err := profilePlan.PrepareUpdate(
		&blogprofilev1.Profile{DisplayNameOverride: &customName},
		&fieldmaskpb.FieldMask{Paths: []string{"display_name_override"}},
		corecrud.UpdateOptions{},
	)
	if err != nil {
		t.Fatalf("PrepareUpdate profile set: %v", err)
	}
	updatedProf, err := profileUC.UpdateMyProfile(aliceCtx, &userpb.User{UserId: "alice"}, &prepSet)
	if err != nil || updatedProf.GetEffectiveAuthor().GetDisplayName() != "Alice PenName" {
		t.Fatalf("persona override got (%v, %v)", updatedProf, err)
	}

	prepClear, err := profilePlan.PrepareUpdate(
		&blogprofilev1.Profile{},
		&fieldmaskpb.FieldMask{Paths: []string{"display_name_override"}},
		corecrud.UpdateOptions{},
	)
	if err != nil {
		t.Fatalf("PrepareUpdate profile clear: %v", err)
	}
	clearedProf, err := profileUC.UpdateMyProfile(aliceCtx, &userpb.User{UserId: "alice"}, &prepClear)
	if err != nil || clearedProf.GetEffectiveAuthor().GetDisplayName() != "Alice Writer" {
		t.Fatalf("persona clear fallback got (%v, %v)", clearedProf, err)
	}

	// Admin creates category; Alice creates tag and draft post.
	catDisplay := "Architecture"
	catOrder := int32(2)
	cat, err := catSvc.CreateCategory(adminCtx, &blogcategoryv1.CreateCategoryRequest{
		Category: &blogcategoryv1.Category{DisplayName: &catDisplay, SortOrder: &catOrder},
	})
	if err != nil || cat.GetSortOrder() != 2 {
		t.Fatalf("CreateCategory: (%v, %v)", cat, err)
	}
	tagDisplay := "OpenFGA"
	tag, err := tagSvc.CreateTag(aliceCtx, &blogtagv1.CreateTagRequest{
		Tag: &blogtagv1.Tag{DisplayName: &tagDisplay},
	})
	if err != nil {
		t.Fatalf("CreateTag: %v", err)
	}

	postTitle := "Plateau Blog Architecture"
	postContent := "::alert\nHello\n::\n\n深入解析中文全文检索与权限设计。"
	catRef := cat.GetName()
	createdPost, err := postSvc.CreatePost(aliceCtx, &blogpostv1.CreatePostRequest{
		Post: &blogpostv1.Post{
			Title:           &postTitle,
			ContentMarkdown: &postContent,
			Category:        &catRef,
			Tags:            []string{tag.GetName()},
		},
	})
	if err != nil {
		t.Fatalf("CreatePost: %v", err)
	}

	// Draft must NOT leak into public PostService endpoints.
	if _, err := postSvc.GetPublicPost(ctx, &blogpostv1.GetPublicPostRequest{Slug: createdPost.GetSlug()}); !blogpostv1.IsPostErrorReasonNotFound(err) {
		t.Fatalf("draft post visible in public API: %v", err)
	}

	// Bob (another author) must NOT be able to edit or publish Alice's post.
	if _, err := postSvc.PublishPost(bobCtx, &blogpostv1.PublishPostRequest{Name: createdPost.GetName()}); !securityerrorspb.IsSecurityErrorReasonPermissionDenied(err) {
		t.Fatalf("Bob publish Alice post got %v, want PERMISSION_DENIED", err)
	}

	// Category referenced by active post cannot be deleted.
	if _, err := catSvc.DeleteCategory(adminCtx, &blogcategoryv1.DeleteCategoryRequest{Name: cat.GetName()}); !blogcategoryv1.IsCategoryErrorReasonCategoryInUse(err) {
		t.Fatalf("DeleteCategory in use got %v, want CATEGORY_IN_USE", err)
	}

	// Alice publishes her post.
	published, err := postSvc.PublishPost(aliceCtx, &blogpostv1.PublishPostRequest{
		Name: createdPost.GetName(),
		Etag: createdPost.GetEtag(),
	})
	if err != nil || published.GetStatus() != blogpostv1.PostStatus_POST_STATUS_PUBLISHED {
		t.Fatalf("PublishPost got (%v, %v)", published, err)
	}

	// Public site stats reflect the published post, category, and tag.
	pubSite, err := siteSvc.GetPublicSite(ctx, &blogsitev1.GetPublicSiteRequest{})
	if err != nil || pubSite.GetPublishedPostCount() != 1 || pubSite.GetCategoryCount() != 1 || pubSite.GetTagCount() != 1 {
		t.Fatalf("GetPublicSite got (%v, %v)", pubSite, err)
	}

	// Stale etag update must return 409 ETAG_MISMATCH.
	newTitle := "Updated Title"
	if _, err := postSvc.UpdatePost(aliceCtx, &blogpostv1.UpdatePostRequest{
		Post: &blogpostv1.Post{
			Name:  published.GetName(),
			Title: &newTitle,
			Etag:  "stale-etag",
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"title"}},
	}); !blogpostv1.IsPostErrorReasonEtagMismatch(err) {
		t.Fatalf("stale etag update got %v, want ETAG_MISMATCH", err)
	}

	// Rename published post slug and verify 301 redirect flag on old slug.
	oldSlug := published.GetSlug()
	nextSlug := "plateau-blog-v1-guide"
	renamed, err := postSvc.UpdatePost(aliceCtx, &blogpostv1.UpdatePostRequest{
		Post: &blogpostv1.Post{
			Name: published.GetName(),
			Slug: &nextSlug,
			Etag: published.GetEtag(),
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"slug"}},
	})
	if err != nil || renamed.GetSlug() != nextSlug {
		t.Fatalf("UpdatePost slug got (%v, %v)", renamed, err)
	}

	pubResp, err := postSvc.GetPublicPost(ctx, &blogpostv1.GetPublicPostRequest{Slug: oldSlug})
	if err != nil || !pubResp.GetRedirected() || pubResp.GetPost().GetSlug() != nextSlug {
		t.Fatalf("GetPublicPost by historical slug got (%v, %v), want redirected=true to %s", pubResp, err, nextSlug)
	}

	// Search fallback hits Chinese content on published post, and disappears after archive.
	searchResp, err := postSvc.SearchPublicPosts(ctx, &blogpostv1.SearchPublicPostsRequest{Query: "中文全文检索"})
	if err != nil || len(searchResp.GetHits()) != 1 {
		t.Fatalf("SearchPublicPosts got (%v, %v), want 1 hit", searchResp, err)
	}

	if _, err := postSvc.ArchivePost(adminCtx, &blogpostv1.ArchivePostRequest{Name: renamed.GetName()}); err != nil {
		t.Fatalf("site admin ArchivePost failed: %v", err)
	}
	searchAfterArchive, err := postSvc.SearchPublicPosts(ctx, &blogpostv1.SearchPublicPostsRequest{Query: "中文全文检索"})
	if err != nil || len(searchAfterArchive.GetHits()) != 0 {
		t.Fatalf("archived post still in search: (%v, %v)", searchAfterArchive, err)
	}
}
