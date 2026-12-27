package logic

import (
	"context"
	"fmt"

	"base/internal/auth"
	"base/internal/model"
	"base/internal/svc"
	"base/internal/types"
)

// FavoriteLogic 收藏与快捷访问（F12）
type FavoriteLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewFavoriteLogic 创建 FavoriteLogic
func NewFavoriteLogic(ctx context.Context, svcCtx *svc.ServiceContext) *FavoriteLogic {
	return &FavoriteLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *FavoriteLogic) userID() string {
	if claims := auth.FromContext(l.ctx); claims != nil && claims.Subject != "" {
		return claims.Subject
	}
	return "dev"
}

// Add 添加收藏
func (l *FavoriteLogic) Add(req types.FavoriteReq) (*types.FavoriteResp, error) {
	if req.ID == "" {
		return nil, fmt.Errorf("%w: id is required", ErrInvalidArgument)
	}
	if req.Type == "" {
		return nil, fmt.Errorf("%w: type is required", ErrInvalidArgument)
	}
	f := &model.Favorite{
		ID: req.ID, UserID: l.userID(), Type: req.Type, Spec: req.Spec,
	}
	inserted, err := l.svcCtx.Store.CreateFavorite(l.ctx, f)
	if err != nil {
		return nil, err
	}
	if !inserted {
		return nil, fmt.Errorf("%w: favorite %s already exists", ErrInvalidArgument, req.ID)
	}
	return favoriteToResp(f), nil
}

// List 收藏列表
func (l *FavoriteLogic) List(limit, offset int) ([]*types.FavoriteResp, error) {
	items, err := l.svcCtx.Store.ListFavorites(l.ctx, l.userID(), limit, offset)
	if err != nil {
		return nil, err
	}
	out := make([]*types.FavoriteResp, 0, len(items))
	for _, f := range items {
		out = append(out, favoriteToResp(f))
	}
	return out, nil
}

// Delete 删除收藏
func (l *FavoriteLogic) Delete(id string) error {
	return l.svcCtx.Store.DeleteFavorite(l.ctx, l.userID(), id)
}

func favoriteToResp(f *model.Favorite) *types.FavoriteResp {
	return &types.FavoriteResp{
		ID: f.ID, UserID: f.UserID, Type: f.Type, Spec: f.Spec, CreatedAt: f.CreatedAt,
	}
}
