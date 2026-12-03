package data

import (
	"context"
	"fmt"
	"strings"

	blogauthv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/auth/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	fgasdk "github.com/openfga/go-sdk"
	fgaclient "github.com/openfga/go-sdk/client"
)

type openFGARoleRepo struct {
	fga *fgaclient.OpenFgaClient
}

// NewRoleRepo constructs biz.RoleRepo backed by OpenFGA.
func NewRoleRepo(data *Data) (biz.RoleRepo, error) {
	if data == nil || data.fga == nil {
		return nil, fmt.Errorf("blog role repo: OpenFGA client is nil")
	}
	return &openFGARoleRepo{fga: data.fga}, nil
}

func (r *openFGARoleRepo) readTuplesForObject(ctx context.Context, object string) ([]fgasdk.Tuple, error) {
	var all []fgasdk.Tuple
	var token string
	for {
		req := r.fga.Read(ctx).Body(fgaclient.ClientReadRequest{
			Object: fgasdk.PtrString(object),
		})
		if token != "" {
			req = req.Options(fgaclient.ClientReadOptions{
				ContinuationToken: fgasdk.PtrString(token),
			})
		}
		resp, err := req.Execute()
		if err != nil {
			return nil, fmt.Errorf("read OpenFGA tuples for %s: %w", object, err)
		}
		all = append(all, resp.GetTuples()...)
		token = resp.GetContinuationToken()
		if token == "" {
			break
		}
	}
	return all, nil
}

func (r *openFGARoleRepo) ListDirectSiteRoles(ctx context.Context, siteID string) (map[string]blogauthv1.BlogRole, error) {
	tuples, err := r.readTuplesForObject(ctx, biz.BlogResourceType+":"+siteID)
	if err != nil {
		return nil, err
	}
	roles := make(map[string]blogauthv1.BlogRole)
	for _, t := range tuples {
		key := t.GetKey()
		userField := key.GetUser()
		// Strictly keep direct human user:<id> tuples and ignore non-human tuples like platform:default.
		if !strings.HasPrefix(userField, "user:") || strings.Contains(userField, "#") {
			continue
		}
		uid := strings.TrimPrefix(userField, "user:")
		switch key.GetRelation() {
		case biz.RelationAdmin:
			roles[uid] = blogauthv1.BlogRole_BLOG_ROLE_ADMIN
		case biz.RelationAuthor:
			if roles[uid] != blogauthv1.BlogRole_BLOG_ROLE_ADMIN {
				roles[uid] = blogauthv1.BlogRole_BLOG_ROLE_AUTHOR
			}
		}
	}
	return roles, nil
}

func (r *openFGARoleRepo) SetDirectSiteRole(ctx context.Context, siteID, userID string, role blogauthv1.BlogRole) error {
	object := biz.BlogResourceType + ":" + siteID
	subject := "user:" + userID

	tuples, err := r.readTuplesForObject(ctx, object)
	if err != nil {
		return err
	}
	existing := make(map[string]bool)
	for _, t := range tuples {
		key := t.GetKey()
		if key.GetUser() == subject {
			existing[key.GetRelation()] = true
		}
	}

	var wantRelation string
	switch role {
	case blogauthv1.BlogRole_BLOG_ROLE_ADMIN:
		wantRelation = biz.RelationAdmin
	case blogauthv1.BlogRole_BLOG_ROLE_AUTHOR:
		wantRelation = biz.RelationAuthor
	}

	var writes []fgaclient.ClientTupleKey
	var deletes []fgaclient.ClientTupleKeyWithoutCondition
	for _, rel := range []string{biz.RelationAdmin, biz.RelationAuthor} {
		if rel == wantRelation {
			if !existing[rel] {
				writes = append(writes, fgaclient.ClientTupleKey{
					User: subject, Relation: rel, Object: object,
				})
			}
		} else if existing[rel] {
			deletes = append(deletes, fgaclient.ClientTupleKeyWithoutCondition{
				User: subject, Relation: rel, Object: object,
			})
		}
	}

	if len(writes) == 0 && len(deletes) == 0 {
		return nil
	}
	_, err = r.fga.Write(ctx).Body(fgaclient.ClientWriteRequest{
		Writes:  writes,
		Deletes: deletes,
	}).Execute()
	if err != nil {
		return fmt.Errorf("write OpenFGA site role tuple: %w", err)
	}
	return nil
}

func (r *openFGARoleRepo) bindOwnedResource(ctx context.Context, siteID, resourceType, resourceID, ownerUserID string) error {
	obj := resourceType + ":" + resourceID
	_, err := r.fga.Write(ctx).Body(fgaclient.ClientWriteRequest{
		Writes: []fgaclient.ClientTupleKey{
			{User: biz.BlogResourceType + ":" + siteID, Relation: biz.RelationSite, Object: obj},
			{User: "user:" + ownerUserID, Relation: biz.RelationOwner, Object: obj},
		},
	}).Execute()
	if err != nil {
		return fmt.Errorf("bind OpenFGA %s owner tuples: %w", resourceType, err)
	}
	return nil
}

func (r *openFGARoleRepo) unbindOwnedResource(ctx context.Context, resourceType, resourceID string) error {
	obj := resourceType + ":" + resourceID
	tuples, err := r.readTuplesForObject(ctx, obj)
	if err != nil {
		return err
	}
	if len(tuples) == 0 {
		return nil
	}
	deletes := make([]fgaclient.ClientTupleKeyWithoutCondition, 0, len(tuples))
	for _, t := range tuples {
		k := t.GetKey()
		deletes = append(deletes, fgaclient.ClientTupleKeyWithoutCondition{
			User: k.GetUser(), Relation: k.GetRelation(), Object: k.GetObject(),
		})
	}
	_, err = r.fga.Write(ctx).Body(fgaclient.ClientWriteRequest{
		Deletes: deletes,
	}).Execute()
	if err != nil {
		return fmt.Errorf("unbind OpenFGA %s tuples: %w", resourceType, err)
	}
	return nil
}

func (r *openFGARoleRepo) BindPostOwner(ctx context.Context, siteID, postID, ownerUserID string) error {
	return r.bindOwnedResource(ctx, siteID, biz.PostResourceType, postID, ownerUserID)
}

func (r *openFGARoleRepo) UnbindPost(ctx context.Context, _, postID, _ string) error {
	return r.unbindOwnedResource(ctx, biz.PostResourceType, postID)
}

func (r *openFGARoleRepo) BindAttachmentOwner(ctx context.Context, siteID, attachmentID, ownerUserID string) error {
	return r.bindOwnedResource(ctx, siteID, biz.AttachmentResourceType, attachmentID, ownerUserID)
}

func (r *openFGARoleRepo) UnbindAttachment(ctx context.Context, _, attachmentID, _ string) error {
	return r.unbindOwnedResource(ctx, biz.AttachmentResourceType, attachmentID)
}

func (r *openFGARoleRepo) BindComment(ctx context.Context, siteID, commentID, postID, ownerUserID string) error {
	obj := biz.CommentResourceType + ":" + commentID
	writes := []fgaclient.ClientTupleKey{
		{User: biz.BlogResourceType + ":" + siteID, Relation: biz.RelationSite, Object: obj},
	}
	if postID != "" {
		writes = append(writes, fgaclient.ClientTupleKey{
			User: biz.PostResourceType + ":" + postID, Relation: biz.RelationPost, Object: obj,
		})
	}
	if ownerUserID != "" {
		writes = append(writes, fgaclient.ClientTupleKey{
			User: "user:" + ownerUserID, Relation: biz.RelationOwner, Object: obj,
		})
	}
	_, err := r.fga.Write(ctx).Body(fgaclient.ClientWriteRequest{Writes: writes}).Execute()
	if err != nil {
		return fmt.Errorf("bind OpenFGA comment tuples: %w", err)
	}
	return nil
}

func (r *openFGARoleRepo) UnbindComments(ctx context.Context, commentIDs []string) error {
	for _, id := range commentIDs {
		if err := r.unbindOwnedResource(ctx, biz.CommentResourceType, id); err != nil {
			return err
		}
	}
	return nil
}

func (r *openFGARoleRepo) UnbindCommentOwner(ctx context.Context, commentID, ownerUserID string) error {
	if ownerUserID == "" {
		return nil
	}
	_, err := r.fga.Write(ctx).Body(fgaclient.ClientWriteRequest{
		Deletes: []fgaclient.ClientTupleKeyWithoutCondition{
			{
				User:     "user:" + ownerUserID,
				Relation: biz.RelationOwner,
				Object:   biz.CommentResourceType + ":" + commentID,
			},
		},
	}).Execute()
	if err != nil {
		return fmt.Errorf("unbind OpenFGA comment owner tuple: %w", err)
	}
	return nil
}
