// JecoNAS panel - servidor web unico (API + SPA embebida) para ReadyNAS RN104.
package main

import (
	"crypto/tls"
	"embed"
	"flag"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"fmt"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"
)

// Version se incrusta en compilacion: -ldflags "-X main.Version=1.0.0"
var Version = "dev"

//go:embed web
var webFS embed.FS

var (
	flagListen    = flag.String("listen", ":80", "direccion HTTP")
	flagTLS       = flag.String("tls", ":443", "direccion HTTPS (vacio = desactivado)")
	flagAllowHTTP = flag.Bool("allow-http", false, "servir el panel en HTTP plano sin redirigir a HTTPS")
	flagData      = flag.String("data", "/etc/jeconas", "directorio de configuracion/estado")
	flagMock      = flag.Bool("mock", false, "hardware simulado (vista previa en PC x86_64)")
)

var (
	mock    bool
	dataDir string
	fsRoot  = "/" // en modo mock los ficheros de sistema se escriben en <data>/mockroot
)

func main() {
	flag.Parse()
	mock = *flagMock
	dataDir = *flagData
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		log.Fatal(err)
	}
	_ = os.Chmod(dataDir, 0o700)
	if mock {
		fsRoot = filepath.Join(dataDir, "mockroot")
		mockInit()
	}
	if !mock {
		if tz := readFileTrim("/etc/timezone"); tz != "" {
			_ = reloadLocalTimezone(tz)
		}
		go func() {
			_, _ = run("mount", "-o", "remount,noatime,nodiratime,commit=600", "/")
		}()
	}
	authInit()
	devLogInit()
	ddnsInit()
	metricsInit()
	go cpuSampler()
	go fanThermalLoop()
	go applySavedSpindown()
	go alertMonitorLoop()
	go lcdCarouselLoop()
	go buttonEventLoop()
	go backupSchedulerLoop()
	go powerScheduleLoop()
	go startDiscoveryServices()
	go aptAutoCheckLoop()
	go fwAutoCheckLoop()
	go dhcpFallbackLoop()
	go ipv6BootRescueLoop()
	go sataBayLEDLoop()
	go driveShareSyncLoop()
	go maintenanceScheduleLoop()
	go ensureBtrfsMountsOnBoot()
	go startDLNAService()
	go initRouterOnBoot()
	go initFirewallOnBoot()
	go initInstalledAppsOnBoot()
	go ddnsLoop()
	go recyclePurgeLoop()
	go cloudBackupSchedulerLoop()
	go configBackupSchedulerLoop()
	go acmeRenewalLoop()
	go startOrReloadWebDAV()

	mux := buildAppMux()
	h := logMW(secHeadersMW(authMW(mux)))
	httpAddr, tlsAddr := effectivePanelListenAddrs(*flagListen, *flagTLS)

	tlsActive := false
	if tlsAddr != "" {
		if _, err := loadOrCreateCert(); err != nil {
			log.Printf("TLS desactivado: %v", err)
		} else if ln, err := net.Listen("tcp", tlsAddr); err != nil {
			log.Printf("TLS desactivado (listen %s): %v", tlsAddr, err)
		} else {
			tlsActive = true
			tlsSrv := &http.Server{
				Handler:           h,
				TLSConfig:         &tls.Config{GetCertificate: getActiveCertificate, MinVersion: tls.VersionTLS12},
				ReadHeaderTimeout: 10 * time.Second,
				IdleTimeout:       60 * time.Second,
				MaxHeaderBytes:    1 << 16,
			}
			go func() {
				log.Printf("HTTPS en %s", tlsAddr)
				log.Printf("HTTPS: %v", tlsSrv.ServeTLS(ln, "", ""))
			}()
		}
	}

	httpHandler := h
	if tlsActive && !mock && !*flagAllowHTTP {
		// En hardware real redirigir HTTP -> HTTPS (permitiendo antes el reto ACME http-01)
		_, tlsPort, _ := net.SplitHostPort(tlsAddr)
		httpHandler = secHeadersMW(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if handleACMEChallenge(w, r) {
				return
			}
			if handlePXEHTTP(w, r) {
				return
			}
			host := r.Host
			if hOnly, _, err := net.SplitHostPort(host); err == nil {
				host = hOnly
			}
			host = strings.Trim(host, "[]")
			if tlsPort != "" && tlsPort != "443" {
				host = net.JoinHostPort(host, tlsPort)
			} else if strings.Contains(host, ":") {
				host = "[" + host + "]"
			}
			http.Redirect(w, r, "https://"+host+r.URL.RequestURI(), http.StatusPermanentRedirect)
		}))
		log.Printf("HTTP en %s redirigiendo a HTTPS (%s)", httpAddr, tlsAddr)
	} else {
		log.Printf("JecoNAS panel %s escuchando en %s (mock=%v)", Version, httpAddr, mock)
	}
	srv := &http.Server{
		Addr:              httpAddr,
		Handler:           httpHandler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 16,
	}
	log.Fatal(srv.ListenAndServe())
}

func buildAppMux() *http.ServeMux {
	mux := http.NewServeMux()
	routes(mux)
	mux.HandleFunc("GET /.well-known/acme-challenge/{token}", func(w http.ResponseWriter, r *http.Request) {
		if !handleACMEChallenge(w, r) {
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc("GET /s/{token}", handlePublicShareLink)
	mux.HandleFunc("POST /s/{token}", handlePublicShareLink)
	mux.HandleFunc("GET /pxe/boot.ipxe", handlePXEBootScript)
	mux.HandleFunc("GET /pxe/wimboot", handlePXEWimbootDownload)
	mux.HandleFunc("GET /pxe/win/{name}", handlePXEWinFileDownload)
	mux.HandleFunc("GET /pxe/iso/{name}", handlePXEISODownload)
	mux.HandleFunc("GET /admin", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/", http.StatusFound)
	})
	mux.HandleFunc("GET /admin/{rest...}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/", http.StatusFound)
	})
	sub, _ := fs.Sub(webFS, "web")
	static := http.FileServer(http.FS(sub))
	mux.Handle("GET /", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		static.ServeHTTP(w, r)
	}))
	return mux
}

func routes(m *http.ServeMux) {
	// sesion
	m.HandleFunc("GET /api/login-info", api(getLoginInfo))
	m.HandleFunc("POST /api/login", handleLogin)
	m.HandleFunc("POST /api/logout", handleLogout)
	m.HandleFunc("GET /api/session", api(getSession))
	m.HandleFunc("POST /api/auth/password", api(postAdminPassword))
	m.HandleFunc("POST /api/auth/recover/request", api(postAuthRecoverRequest))
	m.HandleFunc("POST /api/auth/recover/confirm", api(postAuthRecoverConfirm))
	m.HandleFunc("GET /api/auth/2fa", api(get2FAStatus))
	m.HandleFunc("POST /api/auth/2fa/setup", api(post2FASetup))
	m.HandleFunc("POST /api/auth/2fa/enable", api(post2FAEnable))
	m.HandleFunc("POST /api/auth/2fa/disable", api(post2FADisable))
	m.HandleFunc("POST /api/session/timeout", api(postSessionTimeout))
	m.HandleFunc("POST /api/session/ping", api(postSessionPing))
	m.HandleFunc("GET /api/tasks/progress", api(getTaskProgress))
	m.HandleFunc("GET /api/wizard/state", api(getWizardState))
	m.HandleFunc("POST /api/wizard/apply", handleWizardApply)
	m.HandleFunc("GET /api/devlog/status", api(getDevLogStatus))
	m.HandleFunc("POST /api/devlog/toggle", api(postDevLogToggle))
	m.HandleFunc("GET /api/devlog/pull", api(getDevLogPull))
	m.HandleFunc("POST /api/devlog/client", api(postDevLogClient))
	m.HandleFunc("POST /api/devlog/clear", api(postDevLogClear))
	m.HandleFunc("GET /api/devlog/download", handleDevLogDownload)
	// INICIO + LCD & Botón Frontal
	m.HandleFunc("GET /api/home", api(getHome))
	m.HandleFunc("GET /api/metrics/history", api(getMetricsHistory))
	m.HandleFunc("GET /api/topbar", api(getTopbar))
	m.HandleFunc("GET /api/processes", api(getProcesses))
	m.HandleFunc("GET /api/lcd", api(getLCD))
	m.HandleFunc("POST /api/lcd", api(postLCD))
	m.HandleFunc("GET /api/lcd/config", api(getLCDButtonConfig))
	m.HandleFunc("POST /api/lcd/config", api(postLCDConfig))
	m.HandleFunc("POST /api/lcd/step", api(postLCDStep))
	m.HandleFunc("POST /api/lcd/show", api(postLCDShow))
	m.HandleFunc("POST /api/button/config", api(postButtonConfig))
	m.HandleFunc("POST /api/button/test", api(postButtonTest))
	// ALMACENAMIENTO
	m.HandleFunc("GET /api/storage", api(getStorage))
	m.HandleFunc("GET /api/storage/smart", api(getSmartDetail))
	m.HandleFunc("POST /api/storage/scrub", api(postScrub))
	m.HandleFunc("POST /api/storage/trim", api(postVolumeTrim))
	m.HandleFunc("POST /api/storage/balance", api(postBalance))
	m.HandleFunc("POST /api/storage/smarttest", api(postSmartTest))
	m.HandleFunc("POST /api/storage/mount", api(postMount))
	m.HandleFunc("POST /api/storage/umount", api(postUmount))
	m.HandleFunc("POST /api/storage/volume", api(postCreateVolume))
	m.HandleFunc("POST /api/storage/volume/add-disk", api(postVolumeAddDisk))
	m.HandleFunc("POST /api/storage/volume/delete", api(postDeleteVolume))
	m.HandleFunc("POST /api/storage/array/delete", api(postDeleteArray))
	m.HandleFunc("POST /api/storage/array/member", api(postArrayMember))
	m.HandleFunc("POST /api/storage/array/grow", api(postArrayGrow))
	m.HandleFunc("GET /api/storage/os-boot-health", api(getOSBootHealthAPI))
	m.HandleFunc("POST /api/storage/esp/sync", api(postESPSync))
	m.HandleFunc("GET /api/storage/raid/replace/plan", api(getRaidReplacePlan))
	m.HandleFunc("POST /api/storage/raid/replace/step", api(postRaidReplaceStep))
	m.HandleFunc("GET /api/storage/quotas", api(getQuotas))
	m.HandleFunc("POST /api/storage/quotas/toggle", api(postQuotasToggle))
	m.HandleFunc("POST /api/storage/quotas/set", api(postQuotaSet))
	m.HandleFunc("POST /api/storage/disk/wipe", api(postDiskWipe))
	m.HandleFunc("POST /api/storage/disk/spindown", api(postDiskSpindown))
	m.HandleFunc("GET /api/storage/snapshots", api(getSnapshots))
	m.HandleFunc("POST /api/storage/snapshots", api(postSnapshot))
	m.HandleFunc("POST /api/storage/snapshots/schedule", api(postSnapshotSchedule))
	m.HandleFunc("GET /api/storage/maintenance", api(getMaintenance))
	m.HandleFunc("POST /api/storage/maintenance", api(postMaintenance))
	m.HandleFunc("POST /api/storage/maintenance/run", api(postMaintenanceRun))
	m.HandleFunc("GET /api/backups", api(getBackups))
	m.HandleFunc("POST /api/backups/save", api(postBackupSave))
	m.HandleFunc("POST /api/backups/delete", api(postBackupDelete))
	m.HandleFunc("POST /api/backups/run", api(postBackupRun))
	m.HandleFunc("GET /api/backups/cloud", api(getCloudBackups))
	m.HandleFunc("POST /api/backups/cloud/install-rclone", api(postCloudInstallRclone))
	m.HandleFunc("POST /api/backups/cloud/remote/save", api(postCloudRemoteSave))
	m.HandleFunc("POST /api/backups/cloud/remote/delete", api(postCloudRemoteDelete))
	m.HandleFunc("POST /api/backups/cloud/remote/test", api(postCloudRemoteTest))
	m.HandleFunc("POST /api/backups/cloud/job/save", api(postCloudJobSave))
	m.HandleFunc("POST /api/backups/cloud/job/delete", api(postCloudJobDelete))
	m.HandleFunc("POST /api/backups/cloud/job/run", api(postCloudJobRun))
	// RED
	m.HandleFunc("GET /api/network", api(getNetwork))
	m.HandleFunc("POST /api/network/iface", api(postIface))
	m.HandleFunc("POST /api/network/hostname", api(postHostname))
	m.HandleFunc("POST /api/network/dns", api(postDNS))
	m.HandleFunc("POST /api/network/route", api(postRoute))
	m.HandleFunc("POST /api/network/bond", api(postBond))
	m.HandleFunc("POST /api/network/ping", api(postNetPing))
	m.HandleFunc("POST /api/network/iperf", api(postIperf))
	m.HandleFunc("GET /api/network/pppoe", api(getPPPoE))
	m.HandleFunc("POST /api/network/pppoe", api(postPPPoE))
	m.HandleFunc("POST /api/network/bridge", api(postBridge))
	m.HandleFunc("POST /api/network/router", api(postRouter))
	m.HandleFunc("POST /api/network/router/forward/add", api(postRouterForwardAdd))
	m.HandleFunc("POST /api/network/router/forward/delete", api(postRouterForwardDel))
	m.HandleFunc("GET /api/network/router/clients", api(getRouterClients))
	m.HandleFunc("GET /api/network/ddns", api(getDDNS))
	m.HandleFunc("POST /api/network/ddns", api(postDDNS))
	m.HandleFunc("POST /api/network/ddns/update", api(postDDNSUpdate))
	m.HandleFunc("GET /api/network/public-ip", api(getPublicIP))
	m.HandleFunc("GET /api/network/firewall", api(getFirewall))
	m.HandleFunc("POST /api/network/firewall/config", api(postFirewallConfig))
	m.HandleFunc("POST /api/network/firewall/rule/save", api(postFirewallRuleSave))
	m.HandleFunc("POST /api/network/firewall/rule/delete", api(postFirewallRuleDelete))
	m.HandleFunc("POST /api/network/firewall/block", api(postFirewallBlockIP))
	m.HandleFunc("POST /api/network/firewall/unblock", api(postFirewallUnblockIP))
	// WIREGUARD
	m.HandleFunc("GET /api/wg", api(getWG))
	m.HandleFunc("GET /api/wg/live", api(getWGLive))
	m.HandleFunc("POST /api/wg/iface", api(postWGIface))
	m.HandleFunc("POST /api/wg/peer", api(postWGPeer))
	m.HandleFunc("POST /api/wg/action", api(postWGAction))
	m.HandleFunc("POST /api/wg/genkey", api(postWGGenKey))
	m.HandleFunc("POST /api/wg/pubkey", api(postWGPubKey))
	m.HandleFunc("GET /api/wg/client", api(getWGClient))
	m.HandleFunc("GET /api/pxe", api(getPXE))
	m.HandleFunc("POST /api/pxe/config", api(postPXEConfig))
	m.HandleFunc("POST /api/pxe/install", api(postPXEInstall))
	m.HandleFunc("POST /api/pxe/upload", handlePXEISOUpload)
	m.HandleFunc("POST /api/pxe/delete", api(postPXEISODelete))
	m.HandleFunc("POST /api/pxe/wimboot/upload", handlePXEWimbootUpload)
	// USUARIOS Y GRUPOS
	m.HandleFunc("GET /api/users", api(getUsers))
	m.HandleFunc("POST /api/users/add", api(postUserAdd))
	m.HandleFunc("POST /api/users/passwd", api(postUserPasswd))
	m.HandleFunc("POST /api/users/delete", api(postUserDelete))
	m.HandleFunc("POST /api/users/smb", api(postUserSmb))
	m.HandleFunc("GET /api/groups", api(getGroups))
	m.HandleFunc("POST /api/groups/add", api(postGroupAdd))
	m.HandleFunc("POST /api/groups/members", api(postGroupMembers))
	m.HandleFunc("POST /api/groups/delete", api(postGroupDelete))
	// COMPARTIDO, EXPLORADOR WEB Y APPS
	m.HandleFunc("GET /api/shares", api(getShares))
	m.HandleFunc("POST /api/shares/save", api(postShareSave))
	m.HandleFunc("POST /api/shares/delete", api(postShareDelete))
	m.HandleFunc("POST /api/shares/service", api(postShareService))
	m.HandleFunc("POST /api/shares/ftp", api(postFTPRoot))
	m.HandleFunc("GET /api/shares/rsync", api(getRsyncConfig))
	m.HandleFunc("POST /api/shares/rsync", api(postRsyncConfig))
	m.HandleFunc("GET /api/sessions/active", api(getActiveSessions))
	m.HandleFunc("POST /api/shares/recycle/empty", api(postShareRecycleEmpty))
	m.HandleFunc("GET /api/shares/recycle/policy", api(getRecyclePolicy))
	m.HandleFunc("POST /api/shares/recycle/policy", api(postRecyclePolicy))
	m.HandleFunc("POST /api/shares/recycle/purge", api(postRecyclePurge))
	m.HandleFunc("GET /api/shares/webdav", api(getWebDAV))
	m.HandleFunc("POST /api/shares/webdav", api(postWebDAV))
	m.HandleFunc("GET /api/shares/sftp", api(getSFTP))
	m.HandleFunc("POST /api/shares/sftp", api(postSFTP))
	m.HandleFunc("GET /api/shares/discovery", api(getDiscovery))
	m.HandleFunc("POST /api/shares/discovery", api(postDiscovery))
	m.HandleFunc("GET /api/files/list", api(getFilesList))
	m.HandleFunc("POST /api/files/mkdir", api(postFilesMkdir))
	m.HandleFunc("POST /api/files/rename", api(postFilesRename))
	m.HandleFunc("POST /api/files/delete", api(postFilesDelete))
	m.HandleFunc("POST /api/files/upload", handleFilesUpload)
	m.HandleFunc("GET /api/files/download", handleFilesDownload)
	m.HandleFunc("GET /api/files/links", api(getPublicLinks))
	m.HandleFunc("POST /api/files/links/create", api(postPublicLinkCreate))
	m.HandleFunc("POST /api/files/links/delete", api(postPublicLinkDelete))
	m.HandleFunc("POST /api/files/links/prune", api(postPublicLinkPrune))
	m.HandleFunc("GET /api/apps/packages", api(getPackages))
	m.HandleFunc("POST /api/apps/packages/install", api(postPackageInstall))
	m.HandleFunc("POST /api/apps/packages/upload", handlePackageUpload)
	m.HandleFunc("POST /api/apps/packages/uninstall", api(postPackageUninstall))
	m.HandleFunc("GET /api/apps/rustdesk", api(getRustDesk))
	m.HandleFunc("POST /api/apps/rustdesk", api(postRustDesk))
	m.HandleFunc("POST /api/apps/rustdesk/action", api(postRustDeskAction))
	m.HandleFunc("GET /api/apps/rustdesk/client-config", api(getRustDeskClientConfig))
	m.HandleFunc("GET /api/apps/rustdesk/client-setup.exe", handleRustDeskWinSetupDownload)
	m.HandleFunc("POST /api/apps/rustdesk/check", api(postRustDeskCheck))
	m.HandleFunc("GET /api/apps/airdcpp", api(getAirDCPP))
	m.HandleFunc("POST /api/apps/airdcpp", api(postAirDCPP))
	m.HandleFunc("POST /api/apps/airdcpp/action", api(postAirDCPPAction))
	m.HandleFunc("GET /api/apps/transmission", api(getTransmission))
	m.HandleFunc("POST /api/apps/transmission", api(postTransmission))
	m.HandleFunc("POST /api/apps/transmission/action", api(postTransmissionAction))
	// JECONAS SYNC (DRIVE / MIRROR) & DLNA
	m.HandleFunc("GET /api/apps/drive", api(getDriveAdmin))
	m.HandleFunc("POST /api/apps/drive/toggle", api(postDriveToggle))
	m.HandleFunc("POST /api/apps/drive/folder/save", api(postDriveFolderSave))
	m.HandleFunc("POST /api/apps/drive/folder/delete", api(postDriveFolderDelete))
	m.HandleFunc("POST /api/apps/drive/device/create", api(postDriveDeviceCreate))
	m.HandleFunc("POST /api/apps/drive/device/revoke", api(postDriveDeviceRevoke))
	m.HandleFunc("POST /api/apps/drive/peer/test", api(postDrivePeerTest))
	m.HandleFunc("POST /api/apps/drive/peer/save", api(postDrivePeerSave))
	m.HandleFunc("POST /api/apps/drive/peer/delete", api(postDrivePeerDelete))
	m.HandleFunc("POST /api/apps/drive/peer/run", api(postDrivePeerRun))
	m.HandleFunc("GET /api/apps/drive/versions", api(getDriveVersions))
	m.HandleFunc("POST /api/apps/drive/versions/restore", api(postDriveVersionRestore))
	m.HandleFunc("POST /api/apps/drive/versions/delete", api(postDriveVersionDelete))
	m.HandleFunc("GET /api/apps/drive/client/windows", handleDriveWinClientDownload)
	m.HandleFunc("GET /api/apps/dlna", api(getDLNA))
	m.HandleFunc("POST /api/apps/dlna", api(postDLNA))
	// DOCKER / COMPOSE (EXCLUSIVO x86-64; HTTP 501 en armhf)
	m.HandleFunc("GET /api/docker/status", api(getDockerStatus))
	m.HandleFunc("POST /api/docker/install", api(postDockerInstall))
	m.HandleFunc("POST /api/docker/service", api(postDockerService))
	m.HandleFunc("POST /api/docker/container", api(postDockerContainer))
	m.HandleFunc("GET /api/docker/container/logs", api(getDockerContainerLogs))
	m.HandleFunc("POST /api/docker/stack/save", api(postDockerStackSave))
	m.HandleFunc("POST /api/docker/stack/action", api(postDockerStackAction))
	m.HandleFunc("POST /api/docker/prune", api(postDockerPrune))
	m.HandleFunc("GET /api/drive/sync/info", handleDriveSyncInfo)
	m.HandleFunc("GET /api/drive/sync/client", handleDriveSyncClient)
	m.HandleFunc("GET /api/drive/sync/manifest", handleDriveSyncManifest)
	m.HandleFunc("GET /api/drive/sync/file", handleDriveSyncFileGet)
	m.HandleFunc("PUT /api/drive/sync/file", handleDriveSyncFilePut)
	m.HandleFunc("DELETE /api/drive/sync/file", handleDriveSyncFileDelete)
	// AVANZADO
	m.HandleFunc("GET /api/services", api(getServices))
	m.HandleFunc("POST /api/services", api(postService))
	m.HandleFunc("GET /api/logs/stream", handleLogStream)
	m.HandleFunc("POST /api/console/exec", api(postConsoleExec))
	m.HandleFunc("POST /api/firmware/upload", handleFWUpload)
	m.HandleFunc("GET /api/firmware/status", api(getFWStatus))
	m.HandleFunc("GET /api/changelog", api(getChangelog))
	m.HandleFunc("POST /api/firmware/apply", api(postFWApply))
	m.HandleFunc("POST /api/firmware/discard", api(postFWDiscard))
	m.HandleFunc("GET /api/firmware/online", api(getFWOnline))
	m.HandleFunc("POST /api/firmware/online/check", api(postFWOnlineCheck))
	m.HandleFunc("POST /api/firmware/online/config", api(postFWOnlineConfig))
	m.HandleFunc("POST /api/firmware/online/download", api(postFWOnlineDownload))
	m.HandleFunc("GET /api/config/backup", handleConfigBackup)
	m.HandleFunc("POST /api/config/restore", handleConfigRestore)
	m.HandleFunc("GET /api/system/config-backup/schedule", api(getConfigBackupSchedule))
	m.HandleFunc("POST /api/system/config-backup/schedule", api(postConfigBackupSchedule))
	m.HandleFunc("POST /api/system/config-backup/run", api(postConfigBackupRun))
	m.HandleFunc("GET /api/system/config-backup/list", api(getConfigBackupList))
	m.HandleFunc("GET /api/system/config-backup/download", handleConfigBackupDownload)
	m.HandleFunc("POST /api/system/config-backup/delete", api(postConfigBackupDelete))
	m.HandleFunc("GET /api/system/timezone", api(getTimezone))
	m.HandleFunc("POST /api/system/timezone", api(postTimezone))
	m.HandleFunc("POST /api/system/time/sync-browser", api(postSyncBrowserTime))
	m.HandleFunc("GET /api/alerts", api(getAlerts))
	m.HandleFunc("POST /api/alerts", api(postAlerts))
	m.HandleFunc("POST /api/alerts/test", api(postAlertsTest))
	m.HandleFunc("GET /api/updates/status", api(getUpdatesStatus))
	m.HandleFunc("POST /api/updates/action", api(postUpdatesAction))
	m.HandleFunc("POST /api/updates/config", api(postUpdatesConfig))
	m.HandleFunc("POST /api/system/reset", api(postSystemReset))
	m.HandleFunc("GET /api/system/ca.crt", handleDownloadCA)
	m.HandleFunc("POST /api/system/cert/regen", api(postRegenCert))
	m.HandleFunc("GET /api/system/ports", api(getPanelPorts))
	m.HandleFunc("POST /api/system/ports", api(postPanelPorts))
	m.HandleFunc("GET /api/system/acme", api(getACMEStatus))
	m.HandleFunc("POST /api/system/acme", api(postACMEConfig))
	m.HandleFunc("POST /api/system/acme/issue", api(postACMEIssue))
	m.HandleFunc("POST /api/system/acme/disable", api(postACMEDisable))
	// ENERGIA
	m.HandleFunc("GET /api/power", api(getPower))
	m.HandleFunc("POST /api/power/action", api(postPowerAction))
	m.HandleFunc("POST /api/power/wol", api(postWOL))
	m.HandleFunc("POST /api/power/wake", api(postWake))
	m.HandleFunc("POST /api/power/fan", api(postFan))
	m.HandleFunc("POST /api/power/led", api(postLED))
	m.HandleFunc("GET /api/power/ups", api(getUPS))
	m.HandleFunc("POST /api/power/ups", api(postUPS))
	m.HandleFunc("POST /api/power/ups/detect", api(postUPSDetect))
	m.HandleFunc("POST /api/power/schedule", api(postPowerSchedule))
}

type statusRecorder struct {
	http.ResponseWriter
	code        int
	wroteHeader bool
}

func (s *statusRecorder) WriteHeader(c int) {
	s.code = c
	s.wroteHeader = true
	s.ResponseWriter.WriteHeader(c)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if !s.wroteHeader {
		if s.code == 0 {
			s.code = http.StatusOK
		}
		s.wroteHeader = true
	}
	return s.ResponseWriter.Write(b)
}
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }
func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func validRequestHost(hostHeader string) bool {
	if hostHeader == "" {
		return false
	}
	h := hostHeader
	if parsed, _, err := net.SplitHostPort(hostHeader); err == nil {
		h = parsed
	}
	h = strings.Trim(strings.ToLower(h), "[]")
	if h == "" || strings.ContainsAny(h, "/\\ \t\r\n@") {
		return false
	}
	if net.ParseIP(h) != nil {
		return true
	}
	hn := strings.ToLower(getHostname())
	if isAllowedDDNSRequestHost(h) || isAllowedACMERequestHost(h) {
		return true
	}
	if h == "localhost" || h == hn || h == hn+".local" ||
		strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".lan") || strings.HasSuffix(h, ".home") ||
		strings.HasSuffix(h, ".internal") || strings.HasSuffix(h, ".box") || strings.HasSuffix(h, ".arpa") {
		return true
	}
	return false
}

func secHeadersMW(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !validRequestHost(r.Host) {
			http.Error(w, "Misdirected Request (invalid Host)", http.StatusMisdirectedRequest)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		if r.TLS != nil {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

func logMW(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, code: 200}
		t := time.Now()
		defer func() {
			if rv := recover(); rv != nil {
				st := string(debug.Stack())
				log.Printf("PANIC %s %s: %v\n%s", r.Method, r.URL.Path, rv, st)
				devLogAdd("SRV", "ERROR", "PANIC", fmt.Sprintf("%s %s: %v", r.Method, r.URL.Path, rv), st)
				if !rec.wroteHeader {
					writeJSON(rec, http.StatusInternalServerError, H{"error": "error interno del servidor"})
				}
			}
		}()
		next.ServeHTTP(rec, r)
		p := r.URL.Path
		dur := time.Since(t)
		sensitiveGet := p == "/api/config/backup" || p == "/api/system/config-backup/download" || p == "/api/wg/client" || p == "/api/logs/stream" || p == "/api/files/download" || p == "/api/devlog/download" || p == "/api/apps/rustdesk/client-setup.exe"
		if strings.HasPrefix(p, "/api/") && (r.Method != "GET" || sensitiveGet) {
			log.Printf("%s %s %s %d %s", r.RemoteAddr, r.Method, p, rec.code, dur.Round(time.Millisecond))
		}
		if devLogEnabled() && strings.HasPrefix(p, "/api/") {
			noisy := p == "/api/topbar" || p == "/api/home" || p == "/api/processes" || p == "/api/devlog/pull" || p == "/api/devlog/client" || p == "/api/tasks/progress"
			if !noisy || rec.code >= 400 || dur >= 2*time.Second {
				lvl := "INFO"
				if rec.code >= 500 {
					lvl = "ERROR"
				} else if rec.code >= 400 {
					lvl = "WARN"
				}
				devLogAdd("SRV", lvl, "HTTP", fmt.Sprintf("%s %s -> %d (%s)", r.Method, p, rec.code, dur.Round(time.Millisecond)), "ip="+r.RemoteAddr)
			}
		}
	})
}
