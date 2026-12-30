package webui_service

import (
	"context"
	"io"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"sync"
	"syscall"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/sirupsen/logrus"

	"github.com/free5gc/webconsole/backend/WebUI"
	"github.com/free5gc/webconsole/backend/billing"
	"github.com/free5gc/webconsole/backend/factory"
	"github.com/free5gc/webconsole/backend/internal/db"
	"github.com/free5gc/webconsole/backend/internal/db/dbfactory"
	"github.com/free5gc/webconsole/backend/logger"
	"github.com/free5gc/webconsole/backend/webui_context"
)

// Configuration constants
const (
	CorsMaxAge            = 86400
	ServerShutdownTimeout = 3 * time.Second
)

type WebuiApp struct {
	cfg      *factory.Config
	webuiCtx *webui_context.WEBUIContext

	// ctx is canceled by Terminate, which is what stops the NF heartbeat.
	ctx    context.Context
	cancel context.CancelFunc

	// Closed when the startup registration goroutine exits; IsRegistered is only safe to read after that.
	registrationDone chan struct{}

	wg            *sync.WaitGroup
	server        *http.Server
	billingServer *billing.BillingDomain
}

func NewApp(cfg *factory.Config) (*WebuiApp, error) {
	webui := &WebuiApp{
		cfg:              cfg,
		wg:               &sync.WaitGroup{},
		registrationDone: make(chan struct{}),
	}
	webui.SetLogEnable(cfg.GetLogEnable())
	webui.SetLogLevel(cfg.GetLogLevel())
	webui.SetReportCaller(cfg.GetLogReportCaller())

	if err := webui_context.Init(); err != nil {
		return nil, err
	}
	webui.webuiCtx = webui_context.GetSelf()
	webui.ctx, webui.cancel = context.WithCancel(context.Background())
	return webui, nil
}

func (a *WebuiApp) SetLogEnable(enable bool) {
	logger.MainLog.Infof("Log enable is set to [%v]", enable)
	if enable && logger.Log.Out == os.Stderr {
		return
	} else if !enable && logger.Log.Out == io.Discard {
		return
	}
	a.cfg.SetLogEnable(enable)
	if enable {
		logger.Log.SetOutput(os.Stderr)
	} else {
		logger.Log.SetOutput(io.Discard)
	}
}

func (a *WebuiApp) SetLogLevel(level string) {
	lvl, err := logrus.ParseLevel(level)
	if err != nil {
		logger.MainLog.Warnf("Log level [%s] is invalid", level)
		return
	}
	logger.MainLog.Infof("Log level is set to [%s]", level)
	if lvl == logger.Log.GetLevel() {
		return
	}
	a.cfg.SetLogLevel(level)
	logger.Log.SetLevel(lvl)
}

func (a *WebuiApp) SetReportCaller(reportCaller bool) {
	logger.MainLog.Infof("Report Caller is set to [%v]", reportCaller)
	if reportCaller == logger.Log.ReportCaller {
		return
	}
	a.cfg.SetLogReportCaller(reportCaller)
	logger.Log.SetReportCaller(reportCaller)
}

func (a *WebuiApp) Start(tlsKeyLogPath string) {
	// get config file info from WebUIConfig
	dbCfg := factory.WebuiConfig.Configuration.Db
	webServer := factory.WebuiConfig.Configuration.WebServer
	billingServer := factory.WebuiConfig.Configuration.BillingServer

	// Connect to the database before anything that uses it.
	dbOp, dbErr := connectDb(a.ctx, dbRetryInterval, dbRetryLimit,
		func(ctx context.Context) (db.WebconsoleDbOperation, error) {
			return dbfactory.NewWebconsoleDb(ctx, dbCfg)
		})
	if dbErr != nil {
		// Exit with a non-zero code, so that a supervisor can restart webconsole.
		logger.InitLog.Fatalf("Server start err: %+v", dbErr)
	}
	a.webuiCtx.DB = dbOp

	logger.InitLog.Infoln("Server started")

	a.wg.Add(1)
	signalChannel := make(chan os.Signal, 1)
	signal.Notify(signalChannel, os.Interrupt, syscall.SIGTERM)
	go func() {
		defer func() {
			if p := recover(); p != nil {
				// Print stack for panic to log. Fatalf() will let program exit.
				logger.InitLog.Fatalf("panic: %v\n%s", p, string(debug.Stack()))
			}
		}()

		<-signalChannel
		a.Terminate()
		a.wg.Done()
	}()

	go func() {
		defer close(a.registrationDone)
		if err := webui_context.SendNFRegistration(a.ctx, true); err != nil {
			// Shutdown ends the startup registration early; anything else is an
			// OAuth2 misconfiguration that leaves the webconsole unregistered.
			if a.ctx.Err() != nil {
				logger.InitLog.Debugln(err)
			} else {
				logger.InitLog.Errorf("Webconsole-AF NRF registration failed: %v", err)
			}
			return
		}
		a.webuiCtx.IsRegistered = true
		// Only a registered profile has something to keep alive. Start is a no-op
		// once the context is done, so racing Terminate here is safe.
		webui_context.StartHeartbeat(a.ctx, a.wg)
	}()

	router := WebUI.NewRouter()
	WebUI.SetAdmin()
	if err := WebUI.InitJwtKey(); err != nil {
		logger.InitLog.Errorln(err)
		return
	}

	router.Use(cors.New(cors.Config{
		AllowMethods: []string{"GET", "POST", "OPTIONS", "PUT", "PATCH", "DELETE"},
		AllowHeaders: []string{
			"Origin", "Content-Length", "Content-Type", "User-Agent",
			"Referrer", "Host", "Authorization", "Token", "X-Requested-With",
		},
		ExposeHeaders:    []string{"Content-Length"},
		AllowCredentials: true,
		AllowAllOrigins:  true,
		MaxAge:           CorsMaxAge,
	}))

	self := webui_context.GetSelf()
	self.UpdateNfProfiles()

	if billingServer.Enable {
		a.wg.Add(1)
		a.billingServer = billing.OpenServer(a.wg)
		if a.billingServer == nil {
			logger.InitLog.Errorln("Billing Server open error.")
		}
	}

	router.NoRoute(ReturnPublic())

	var addr string
	if webServer != nil {
		addr = webServer.IP + ":" + webServer.PORT
	} else {
		addr = ":5000"
	}

	a.server = &http.Server{
		Addr:    addr,
		Handler: router,
	}
	go func() {
		logger.MainLog.Infof("Http server listening on %+v", addr)
		if err := a.server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.MainLog.Fatalf("listen: %s\n", err)
		}
	}()

	logger.MainLog.Infoln("wait all routine stopped")
	a.wg.Wait()
}

func (a *WebuiApp) Terminate() {
	logger.MainLog.Infoln("Terminating WebUI-AF...")

	// Nothing else cancels the context, and WaitHeartbeatStopped would never return.
	a.cancel()

	if a.billingServer != nil {
		a.billingServer.Stop()
	}

	if a.server != nil {
		logger.MainLog.Infoln("stopping HTTP server")

		ctx, cancel := context.WithTimeout(context.Background(), ServerShutdownTimeout)
		defer cancel()
		if err := a.server.Shutdown(ctx); err != nil {
			logger.MainLog.Fatal("HTTP server forced to shutdown: ", err)
		}
	}

	// Canceled above, so the registration goroutine exits promptly.
	<-a.registrationDone
	// no heartbeat PATCH or re-registration PUT may land after the deregistration
	webui_context.WaitHeartbeatStopped()

	if a.webuiCtx.DB != nil {
		ctx, cancel := context.WithTimeout(context.Background(), ServerShutdownTimeout)
		if err := a.webuiCtx.DB.Close(ctx); err != nil {
			logger.InitLog.Errorf("Close DB err: %+v", err)
		}
		cancel()
	}

	// Deregister with NRF
	if a.webuiCtx.IsRegistered {
		problemDetails, err := webui_context.SendDeregisterNFInstance()
		if problemDetails != nil {
			logger.InitLog.Errorf("Deregister NF instance Failed Problem[%+v]", problemDetails)
		} else if err != nil {
			logger.InitLog.Errorf("Deregister NF instance Error[%+v]", err)
		} else {
			logger.InitLog.Infof("Deregister from NRF successfully")
		}
	}

	logger.MainLog.Infoln("WebUI-AF Terminated")
}
