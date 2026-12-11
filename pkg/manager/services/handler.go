/**
 * @Time: 2026/12/11 10:00
 * @Author: jzechen
 * @File: handler.go
 * @Software: GoLand toresa
 */

package services

import (
	"context"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/services/material"
	"github.com/jzechen/toresa/pkg/manager/services/sina"
)

// Handler 聚合各域的子 Handler，统一实现 services.Interface 供 gin 引擎注入。
type Handler struct {
	Sina     *sina.Handler
	Material *material.Handler
}

// NewHandler 构造聚合服务。
func NewHandler(cfg *config.CollectorManager, mgo mdb.Interface) *Handler {
	return &Handler{
		Sina:     sina.NewSinaHandler(cfg, mgo),
		Material: material.NewMaterialHandler(cfg, mgo),
	}
}

var _ Interface = (*Handler)(nil)

func (h *Handler) Hello(ctx context.Context, req *dto.NullRsp) (*dto.NullRsp, error) {
	return h.Sina.Hello(ctx, req)
}

func (h *Handler) Login(ctx context.Context, req *dto.LoginReq) (*dto.NullRsp, error) {
	return h.Sina.Login(ctx, req)
}

func (h *Handler) CreateCollectTask(ctx context.Context, req *dto.CreateCollectTaskReq) (*dto.CreateCollectTaskRsp, error) {
	return h.Material.CreateCollectTask(ctx, req)
}

func (h *Handler) GetCollectTask(ctx context.Context, req *dto.GetCollectTaskReq) (*dto.CollectTaskRsp, error) {
	return h.Material.GetCollectTask(ctx, req)
}
