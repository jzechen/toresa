/**
 * @Time: 2023/10/20 16:13
 * @Author: jzechen
 * @File: server.go
 * @Software: GoLand collector
 */

package server

import (
	"context"
	"fmt"
	"github.com/jzechen/toresa/pkg/common/apiserver"
	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/server/engine"
	"github.com/jzechen/toresa/pkg/manager/server/engine/gin"
	"github.com/jzechen/toresa/pkg/manager/server/engine/gin/middleware"
	"github.com/jzechen/toresa/pkg/manager/server/rate"
	"github.com/jzechen/toresa/pkg/manager/services"
	"k8s.io/klog/v2"
	"net"
	"net/http"
	"strconv"
	"time"
)

type ManagerServer struct {
	ctx      context.Context
	cfg      *config.CollectorManager
	server   *http.Server
	listener net.Listener
	engine   engine.Interface
	mgo      mdb.Interface
}

func NewCollectorManagerServer(ctx context.Context, cfg *config.CollectorManager) (*ManagerServer, error) {
	klog.V(4).Info("initialize rate limiter")
	rate.InitRateLimiter(&cfg.Server)

	klog.V(4).Info("initialize cors filter")
	middleware.InitCORS(cfg.Server.CORSOrigins)

	klog.V(4).Info("initialize web static root")
	gin.SetWebRoot(cfg.Server.WebRoot)

	klog.V(4).Info("initialize admin jwt secret")
	middleware.InitJWT([]byte(cfg.Admin.JWTSecret))

	klog.V(4).Info("initialize server listener")
	addr := net.JoinHostPort(cfg.Server.Addr, strconv.Itoa(cfg.Server.Port))
	ln, _, err := apiserver.CreateListener("tcp", addr, net.ListenConfig{})
	if err != nil {
		return nil, err
	}

	klog.V(4).Info("initialize the mongoDB client")
	mgo, err := mdb.NewMongoDBImpl(ctx, &cfg.Mongo)
	if err != nil {
		return nil, err
	}

	klog.V(4).Info("register the handlers")
	handler := services.NewHandler(cfg, mgo)

	klog.V(4).Info("generate a web engine")
	ginEngine := gin.NewGinEngine(handler)

	klog.V(4).Info("register http server services")
	httpHandler := ginEngine.CreateHandler()
	srv := &http.Server{
		Addr:           ln.Addr().String(),
		Handler:        httpHandler,
		ReadTimeout:    10 * time.Second,
		WriteTimeout:   10 * time.Second,
		MaxHeaderBytes: 1 << 20,
	}

	//klog.V(2).Info("create MySQL data if tables not exist")
	//err = CreateTablesIfNotExist()
	//if err != nil {
	//	return nil, err
	//}

	return &ManagerServer{
		ctx:      ctx,
		cfg:      cfg,
		server:   srv,
		listener: ln,
		engine:   ginEngine,
		mgo:      mgo,
	}, nil
}

func (rms *ManagerServer) Run() {
	// run api server
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- rms.server.Serve(rms.listener)
	}()

	select {
	case err := <-serveErr:
		if rms.ctx.Err() == nil {
			panic(fmt.Sprintf("Stopped listening on %s due to error: %v", rms.listener.Addr().String(), err))
		}
	case <-rms.ctx.Done():
	}

	// shutdown gracefully
	shutdownCtx, cancel := context.WithTimeout(context.Background(), rms.cfg.Server.RequestTimeout)
	defer cancel()
	if err := rms.server.Shutdown(shutdownCtx); err != nil {
		klog.Errorf("server shutdown: %v", err)
	}
	klog.Infof("Stopped listening on %s", rms.listener.Addr().String())

	rms.close()
}

func (rms *ManagerServer) close() {
	// do some close operation before receives exit signals
	_ = rms.mgo.Close()
}

func CreateTablesIfNotExist() error {
	// create databases tables if needed
	return nil
}
