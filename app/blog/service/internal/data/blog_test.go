package data_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	blogattachmentv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/attachment/v1"
	blogauthv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/auth/v1"
	blogcategoryv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/category/v1"
	blogconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/conf/v1"
	bloglinkv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/link/v1"
	blogpagev1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/page/v1"
	blogpostv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/post/v1"
	blogprofilev1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/profile/v1"
	blogsitev1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/site/v1"
	blogtagv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/tag/v1"
	userpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/user/v1"
	s3pb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/s3/v1"
	securityerrorspb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/errors/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent/enttest"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/service"
	corecrud "github.com/Servora-Kit/plateau/crud"
	infras3 "github.com/Servora-Kit/plateau/infra/s3"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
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
		case strings.HasPrefix(obj, "blog_post:"), strings.HasPrefix(obj, "blog_attachment:"):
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

	d, err := data.NewData(entClient, fgaCli, nil, nil, nil)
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

	// Public site stats reflect the published post, category, tag, total word count, and established time.
	pubSite, err := siteSvc.GetPublicSite(ctx, &blogsitev1.GetPublicSiteRequest{})
	if err != nil || pubSite.GetPublishedPostCount() != 1 || pubSite.GetCategoryCount() != 1 || pubSite.GetTagCount() != 1 || pubSite.GetTotalWordCount() <= 0 || pubSite.GetEstablishedTime() == nil {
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

type fakeS3Object struct {
	body        []byte
	contentType string
}

func newFakeS3Server(t *testing.T) *httptest.Server {
	t.Helper()
	var (
		mu          sync.Mutex
		bucketReady bool
		objects     = make(map[string]fakeS3Object)
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()

		path := strings.TrimPrefix(r.URL.Path, "/")
		if path == "blog" {
			switch r.Method {
			case http.MethodHead:
				if !bucketReady {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				w.WriteHeader(http.StatusOK)
			case http.MethodPut:
				if strings.Contains(r.URL.RawQuery, "policy") {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				bucketReady = true
				w.WriteHeader(http.StatusOK)
			default:
				w.WriteHeader(http.StatusMethodNotAllowed)
			}
			return
		}

		if !strings.HasPrefix(path, "blog/") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		key := strings.TrimPrefix(path, "blog/")
		switch r.Method {
		case http.MethodPut:
			raw, _ := io.ReadAll(r.Body)
			ct := r.Header.Get("Content-Type")
			if ct == "" {
				ct = "application/octet-stream"
			}
			objects[key] = fakeS3Object{body: raw, contentType: ct}
			w.WriteHeader(http.StatusOK)
		case http.MethodHead:
			obj, ok := objects[key]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", obj.contentType)
			w.Header().Set("Content-Length", strconv.Itoa(len(obj.body)))
			w.WriteHeader(http.StatusOK)
		case http.MethodDelete:
			delete(objects, key)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestBlogPhase2AttachmentsPagesAndLinks(t *testing.T) {
	ctx := t.Context()
	entClient := enttest.Open(t, "sqlite3", "file:blog_phase2_test?mode=memory&cache=shared&_fk=1")
	t.Cleanup(func() { _ = entClient.Close() })

	_, fgaCli := newFakeOpenFGAServer(t)
	authorizer, err := openfga.NewDefault(fgaCli)
	if err != nil {
		t.Fatalf("openfga.NewDefault: %v", err)
	}

	s3Srv := newFakeS3Server(t)
	s3Client, s3Cleanup, err := infras3.New(&s3pb.S3{
		Endpoint:        s3Srv.URL,
		PublicEndpoint:  s3Srv.URL,
		Bucket:          "blog",
		AccessKeyId:     "rustfsadmin",
		SecretAccessKey: "rustfsadmin",
	})
	if err != nil {
		t.Fatalf("infras3.New: %v", err)
	}
	t.Cleanup(s3Cleanup)

	d, err := data.NewData(entClient, fgaCli, nil, nil, s3Client)
	if err != nil {
		t.Fatalf("NewData: %v", err)
	}
	profileRepo, _ := data.NewProfileRepo(d)
	roleRepo, _ := data.NewRoleRepo(d)
	siteRepo, _ := data.NewSiteRepo(d)
	attRepo, err := data.NewAttachmentRepo(d)
	if err != nil {
		t.Fatalf("NewAttachmentRepo: %v", err)
	}
	pageRepo, err := data.NewPageRepo(d)
	if err != nil {
		t.Fatalf("NewPageRepo: %v", err)
	}
	linkRepo, err := data.NewLinkRepo(d)
	if err != nil {
		t.Fatalf("NewLinkRepo: %v", err)
	}

	maxBytes := int64(1024)
	cfg := &blogconfpb.Blog{MaxUploadBytes: &maxBytes}
	appCfg := &corepb.App{ExternalUrl: "https://blog.plateau.localhost:8443"}

	profileUC, _ := biz.NewProfileUsecase(cfg, profileRepo, roleRepo)
	authUC, _ := biz.NewAuthUsecase(cfg, profileUC, authorizer)
	siteUC, _ := biz.NewSiteUsecase(cfg, siteRepo, profileRepo, roleRepo)
	attUC, _ := biz.NewAttachmentUsecase(cfg, attRepo, roleRepo, authorizer, nil)
	pageUC, _ := biz.NewPageUsecase(pageRepo)
	linkUC, _ := biz.NewLinkUsecase(cfg, appCfg, siteRepo, linkRepo)

	siteSvc, _ := service.NewSiteService(siteUC)
	attSvc, _ := service.NewAttachmentService(attUC)
	pageSvc, _ := service.NewPageService(pageUC)
	linkSvc, _ := service.NewLinkService(linkUC)

	for _, id := range []string{"platform-admin", "alice", "bob"} {
		nick := id
		if _, err := authUC.SyncLoginUser(ctx, &userpb.User{
			UserId:  id,
			Profile: &userpb.UserProfile{Nickname: &nick},
		}); err != nil {
			t.Fatalf("sync %s: %v", id, err)
		}
	}

	adminCtx := security.WithActor(ctx, security.Actor{Type: security.ActorTypeHuman, ID: "platform-admin"})
	aliceCtx := security.WithActor(ctx, security.Actor{Type: security.ActorTypeHuman, ID: "alice"})
	bobCtx := security.WithActor(ctx, security.Actor{Type: security.ActorTypeHuman, ID: "bob"})

	for _, uid := range []string{"alice", "bob"} {
		if _, err := siteSvc.UpdateSiteUserRole(adminCtx, &blogsitev1.UpdateSiteUserRoleRequest{
			UserId: uid,
			Role:   blogauthv1.BlogRole_BLOG_ROLE_AUTHOR,
		}); err != nil {
			t.Fatalf("grant author %s: %v", uid, err)
		}
	}

	// 1. Attachment upload ticket -> size check -> incomplete check -> PUT -> complete -> isolation -> delete.
	if _, err := attSvc.CreateUploadTicket(aliceCtx, &blogattachmentv1.CreateUploadTicketRequest{
		Filename:  "huge.mp4",
		MimeType:  "video/mp4",
		SizeBytes: 2048,
	}); !blogattachmentv1.IsAttachmentErrorReasonFileTooLarge(err) {
		t.Fatalf("oversized ticket got %v, want FILE_TOO_LARGE", err)
	}

	ticket, err := attSvc.CreateUploadTicket(aliceCtx, &blogattachmentv1.CreateUploadTicketRequest{
		Filename:  "cover.png",
		MimeType:  "image/png",
		SizeBytes: 16,
	})
	if err != nil {
		t.Fatalf("CreateUploadTicket: %v", err)
	}
	attName := ticket.GetAttachment().GetName()

	// Complete before PUT must fail with UPLOAD_NOT_COMPLETED.
	if _, err := attSvc.CompleteAttachmentUpload(aliceCtx, &blogattachmentv1.CompleteAttachmentUploadRequest{
		Name: attName,
	}); !blogattachmentv1.IsAttachmentErrorReasonUploadNotCompleted(err) {
		t.Fatalf("premature complete got %v, want UPLOAD_NOT_COMPLETED", err)
	}

	// Simulate browser PUT directly to presigned URL.
	payload := []byte("0123456789abcdef")
	putReq, err := http.NewRequestWithContext(ctx, http.MethodPut, ticket.GetUploadUrl(), bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("build PUT request: %v", err)
	}
	for k, v := range ticket.GetUploadHeaders() {
		putReq.Header.Set(k, v)
	}
	putResp, err := http.DefaultClient.Do(putReq)
	if err != nil || putResp.StatusCode != http.StatusOK {
		t.Fatalf("presigned PUT got (%v, %v)", putResp, err)
	}
	_ = putResp.Body.Close()

	readyAtt, err := attSvc.CompleteAttachmentUpload(aliceCtx, &blogattachmentv1.CompleteAttachmentUploadRequest{
		Name: attName,
	})
	if err != nil || readyAtt.GetStatus() != blogattachmentv1.AttachmentStatus_ATTACHMENT_STATUS_READY || readyAtt.GetKind() != blogattachmentv1.AttachmentKind_ATTACHMENT_KIND_IMAGE || readyAtt.GetSizeBytes() != int64(len(payload)) {
		t.Fatalf("CompleteAttachmentUpload got (%v, %v)", readyAtt, err)
	}

	// Bob cannot delete Alice's attachment, and Bob's own list is empty.
	if _, err := attSvc.DeleteAttachment(bobCtx, &blogattachmentv1.DeleteAttachmentRequest{Name: attName}); !securityerrorspb.IsSecurityErrorReasonPermissionDenied(err) {
		t.Fatalf("Bob delete Alice attachment got %v, want PERMISSION_DENIED", err)
	}
	bobList, err := attSvc.ListAttachments(bobCtx, &blogattachmentv1.ListAttachmentsRequest{})
	if err != nil || len(bobList.GetAttachments()) != 0 {
		t.Fatalf("Bob ListAttachments got (%v, %v), want 0", bobList, err)
	}

	aliceList, err := attSvc.ListAttachments(aliceCtx, &blogattachmentv1.ListAttachmentsRequest{
		Filter: `kind = ATTACHMENT_KIND_IMAGE`,
	})
	if err != nil || len(aliceList.GetAttachments()) != 1 {
		t.Fatalf("Alice ListAttachments got (%v, %v), want 1 image", aliceList, err)
	}

	if _, err := attSvc.DeleteAttachment(aliceCtx, &blogattachmentv1.DeleteAttachmentRequest{
		Name: attName,
		Etag: readyAtt.GetEtag(),
	}); err != nil {
		t.Fatalf("Alice DeleteAttachment failed: %v", err)
	}

	// 2. Standalone Pages: reserved slug rejection, /links guide page allowed, nav list, and 301 redirect.
	reservedSlug := "posts"
	pageTitle := "About Me"
	if _, err := pageSvc.CreatePage(adminCtx, &blogpagev1.CreatePageRequest{
		Page: &blogpagev1.Page{Slug: &reservedSlug, Title: &pageTitle},
	}); !blogpagev1.IsPageErrorReasonReservedSlug(err) {
		t.Fatalf("reserved slug 'posts' got %v, want RESERVED_SLUG", err)
	}

	linksGuideSlug := "links"
	linksGuideTitle := "友链申请说明"
	linksGuideContent := "欢迎互换友链"
	pubStatus := blogpagev1.PageStatus_PAGE_STATUS_PUBLISHED
	if _, err := pageSvc.CreatePage(adminCtx, &blogpagev1.CreatePageRequest{
		Page: &blogpagev1.Page{
			Slug:            &linksGuideSlug,
			Title:           &linksGuideTitle,
			ContentMarkdown: &linksGuideContent,
			Status:          &pubStatus,
		},
	}); err != nil {
		t.Fatalf("CreatePage slug='links' failed: %v", err)
	}

	aboutSlug := "about"
	showNav := true
	icon := "ph:info-bold"
	aboutPage, err := pageSvc.CreatePage(adminCtx, &blogpagev1.CreatePageRequest{
		Page: &blogpagev1.Page{
			Slug:      &aboutSlug,
			Title:     &pageTitle,
			ShowInNav: &showNav,
			Icon:      &icon,
			Status:    &pubStatus,
		},
	})
	if err != nil {
		t.Fatalf("CreatePage about: %v", err)
	}

	navResp, err := pageSvc.ListPublicNavPages(ctx, &blogpagev1.ListPublicNavPagesRequest{})
	if err != nil || len(navResp.GetItems()) != 1 || navResp.GetItems()[0].GetSlug() != "about" {
		t.Fatalf("ListPublicNavPages got (%v, %v), want [about]", navResp, err)
	}

	renamedPageSlug := "about-author"
	if _, err := pageSvc.UpdatePage(adminCtx, &blogpagev1.UpdatePageRequest{
		Page: &blogpagev1.Page{
			Name: aboutPage.GetName(),
			Slug: &renamedPageSlug,
			Etag: aboutPage.GetEtag(),
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"slug"}},
	}); err != nil {
		t.Fatalf("UpdatePage slug: %v", err)
	}

	pubPage, err := pageSvc.GetPublicPage(ctx, &blogpagev1.GetPublicPageRequest{Slug: "about"})
	if err != nil || !pubPage.GetRedirected() || pubPage.GetPage().GetSlug() != renamedPageSlug {
		t.Fatalf("GetPublicPage historical slug got (%v, %v), want redirected=true", pubPage, err)
	}

	// 3. Friend Links: group + card CRUD, non-empty delete protection, and public /links aggregation.
	groupTitle := "野生博客"
	randomTrue := true
	group, err := linkSvc.CreateLinkGroup(adminCtx, &bloglinkv1.CreateLinkGroupRequest{
		LinkGroup: &bloglinkv1.LinkGroup{
			Title:         &groupTitle,
			RandomInGroup: &randomTrue,
		},
	})
	if err != nil {
		t.Fatalf("CreateLinkGroup: %v", err)
	}

	groupRef := group.GetName()
	friendTitle := "纸鹿摸鱼处"
	friendURI := "https://blog.zhilu.site"
	friendAuthor := "Zhilu"
	card, err := linkSvc.CreateFriendLink(adminCtx, &bloglinkv1.CreateFriendLinkRequest{
		FriendLink: &bloglinkv1.FriendLink{
			Group:   &groupRef,
			Title:   &friendTitle,
			Author:  &friendAuthor,
			SiteUri: &friendURI,
			Archs:   []string{"Nuxt", "Vercel"},
		},
	})
	if err != nil {
		t.Fatalf("CreateFriendLink: %v", err)
	}

	if _, err := linkSvc.DeleteLinkGroup(adminCtx, &bloglinkv1.DeleteLinkGroupRequest{Name: groupRef}); !bloglinkv1.IsLinkErrorReasonGroupNotEmpty(err) {
		t.Fatalf("DeleteLinkGroup non-empty got %v, want GROUP_NOT_EMPTY", err)
	}

	pubLinks, err := linkSvc.ListPublicLinks(ctx, &bloglinkv1.ListPublicLinksRequest{})
	if err != nil || len(pubLinks.GetGroups()) != 1 || len(pubLinks.GetGroups()[0].GetEntries()) != 1 || pubLinks.GetMyFeed().GetSiteUri() != "https://blog.plateau.localhost:8443" {
		t.Fatalf("ListPublicLinks got (%v, %v)", pubLinks, err)
	}

	if _, err := linkSvc.DeleteFriendLink(adminCtx, &bloglinkv1.DeleteFriendLinkRequest{Name: card.GetName()}); err != nil {
		t.Fatalf("DeleteFriendLink: %v", err)
	}
	if _, err := linkSvc.DeleteLinkGroup(adminCtx, &bloglinkv1.DeleteLinkGroupRequest{Name: groupRef}); err != nil {
		t.Fatalf("DeleteLinkGroup empty: %v", err)
	}
}
