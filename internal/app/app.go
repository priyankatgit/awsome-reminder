package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"awesome-reminder/internal/autostart"
	"awesome-reminder/internal/cloudsync"
	"awesome-reminder/internal/cloudsync/atlas"
	"awesome-reminder/internal/core"
	"awesome-reminder/internal/export"
	"awesome-reminder/internal/grab"
	"awesome-reminder/internal/hotkey"
	"awesome-reminder/internal/mailwatch/outlook"
	"awesome-reminder/internal/paths"
	"awesome-reminder/internal/push"
	"awesome-reminder/internal/scheduler"
	"awesome-reminder/internal/secret"
	"awesome-reminder/internal/store"
)

const (
	appName        = "Awesome Reminder"
	captureFlag    = "--capture"
	replyFlag      = "--reply"
	listFlag       = "--list"
	settingsFlag   = "--settings"
	exportDebounce = time.Second
)

// Options configure Run.
type Options struct {
	Assets fs.FS // built frontend (frontend/dist)
	// Tray icons (PNG). Light is the dark glyph for light taskbars, Dark is
	// the white glyph for dark ones, Template the black-on-transparent macOS
	// template image.
	TrayIconLight, TrayIconDark, TrayIconTemplate []byte
	Logger                                        *slog.Logger
	DataDir                                       string   // resolved data folder (required)
	Args                                          []string // launch args (os.Args[1:] minus restart plumbing)
}

// setTrayIcons picks the tray image for the platform: a template image on
// macOS, a light/dark pair on Windows, and the white glyph on Linux (panels
// are dark there and the status-notifier API has no dark-mode variant).
func setTrayIcons(tray *application.SystemTray, o Options) {
	switch runtime.GOOS {
	case "darwin":
		tray.SetTemplateIcon(o.TrayIconTemplate)
	case "windows":
		tray.SetIcon(o.TrayIconLight).SetDarkModeIcon(o.TrayIconDark)
	default:
		tray.SetIcon(o.TrayIconDark)
	}
}

// webviewBrowserArgs are the WebView2 switches for every app window. Memory
// (Task 12b, measured on the idle app with the capture window pre-created):
// --disable-gpu replaces the GPU process's hardware compositor with software
// compositing (64 -> 12 MB private), and --in-process-gpu folds what is left
// into the browser process (one process fewer, about 8 MB less). The windows
// are small and mostly static, rendering looked the same, and the Acrylic
// backdrop is drawn by DWM, not Chromium.
func webviewBrowserArgs() []string { return []string{"--disable-gpu", "--in-process-gpu"} }

// requireDB refuses a data folder without its database. Resolve found one,
// so a missing file means the folder went away since (a drive unplugged);
// opening the store would silently create an empty list there instead.
func requireDB(lay paths.Layout) error {
	if _, err := os.Stat(lay.DB()); err != nil {
		return fmt.Errorf("the data folder %s has no %s: %w", lay.Root, paths.DBFile, err)
	}
	return nil
}

// Run opens the store, wires core, scheduler, exporter and hotkey to the
// Wails application and blocks until the app quits.
func Run(opts Options) error {
	if opts.DataDir == "" {
		return errors.New("no data folder given")
	}
	lay, err := paths.NewLayout(opts.DataDir)
	if err != nil {
		return fmt.Errorf("data folder: %w", err)
	}
	if err := requireDB(lay); err != nil {
		return err
	}
	setAppUserModelID() // before any window exists (Windows taskbar button)
	st, err := store.Open(lay.DB())
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer st.Close()
	if err := repullItemsOnce(st); err != nil {
		log.Printf("notes re-pull: %v", err)
	}

	c := core.New(st, time.Now, time.Local)
	c.SetAttachmentDir(lay.Attachments())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var (
		win    *wailsWindows
		meet   *meetingRunner // meeting notes (registerMeeting)
		tray   *application.SystemTray
		svc    *Service
		badges *badgeWiring
		mail   *MailService     // the client email watch (Outlook)
		cal    *CalendarService // the Outlook calendar (My day, heads-ups)
		// Second-instance requests can arrive before win is assigned below;
		// they are held until ApplicationStarted.
		launches launchQueue
		// The reply hotkey's press handler; it ignores presses until
		// ApplicationStarted gives it the app context.
		replies = &replyOpener{grab: grab.Grab, trusted: grab.AccessibilityTrusted}
	)
	// launch runs a command-line action (first launch or second instance).
	launch := func(a launchAction) {
		switch a {
		case launchCapture:
			win.ShowCapture()
		case launchReply:
			replies.Press(flagKeys)
		case launchSettings:
			win.OpenSettings()
		case launchList:
			win.OpenList("")
		}
	}
	app := application.New(application.Options{
		Name:        appName,
		Description: "Hotkey quick-capture to-dos and reminders",
		Logger:      opts.Logger,
		Assets: application.AssetOptions{
			Handler:    application.AssetFileServerFS(opts.Assets),
			Middleware: attMiddleware(c),
		},
		Mac: application.MacOptions{
			// Tray-only app: keep running with no windows.
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
		Windows: application.WindowsOptions{
			DisableQuitOnLastWindowClosed: true,
			WebviewUserDataPath:           lay.Webview(),
			AdditionalBrowserArgs:         webviewBrowserArgs(),
		},
		Linux: application.LinuxOptions{DisableQuitOnLastWindowClosed: true},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "dev.awesome-reminder.app",
			OnSecondInstanceLaunch: func(d application.SecondInstanceData) {
				a := parseLaunch(d.Args)
				if a == launchNone {
					// A plain second launch (e.g. the Start menu entry).
					a = launchList
				}
				log.Printf("second instance: %s", a)
				launches.Do(func() { launch(a) })
			},
		},
	})
	hotkey.SetMainThreadRunner(application.InvokeSync)

	emit := func(name string, data ...any) { app.Event.Emit(name, data...) }
	sched := scheduler.New(st, func() scheduler.Rules { return appRules(c) }, func(alerts []scheduler.Alert) {
		// Runs inline in the scheduler loop: never block it. The scheduler
		// only fires after Start (ApplicationStarted), when svc is set.
		for _, a := range alerts {
			log.Printf("alert: %s %q due %s missed=%v", a.Key, a.Text, a.DueAt.Local().Format(time.DateTime), a.Missed)
		}
		go svc.showAlerts(alerts)
	}, time.Now)
	exp := export.NewExporter(func() string {
		s, err := c.Settings()
		if err != nil {
			return ""
		}
		// Settings.Validate rejects a relative path; one stored before that
		// check would land in the working directory (System32 at login).
		if s.ExportPath != "" && !filepath.IsAbs(s.ExportPath) {
			log.Printf("export: ignoring relative path %q", s.ExportPath)
			return ""
		}
		return s.ExportPath
	}, c.View, c.Notes, time.Local, exportDebounce)
	defer exp.Close() // writes a pending export; runs before st.Close
	// Sync opens no Mongo client unless a connection string is saved, and
	// never at the caller's pace: Start returns at once.
	syncCtl := newSyncController(syncDeps{
		Core:     c,
		Secret:   secret.New(lay.Root, st),
		Open:     atlasOpen,
		Host:     atlas.Host,
		Classify: atlasClassify,
		OnStatus: func(s cloudsync.Status) {
			emit(EventSyncStatus, s)
			badges.SyncChanged() // tray dot and tooltip; nil-safe before badges exists
		},
		// Off the engine's goroutine, like showAlerts: the alert window
		// calls must not hold up a cycle that shutdown waits for. It does
		// not touch the store.
		OnApplied: func(a []core.Applied) { go svc.remoteApplied(a) },
	})
	// Phone push (off by default: nothing touches the network until enabled).
	pushCtl := newPushController(c, st, lay.Root,
		func(id string) { go svc.dropItemAlerts(id) }, // off the listener, like showAlerts
		func(s push.Status) { emit(EventPushStatus, s) })
	// On the way out, stop the scheduler and wait for a plan in flight, so it
	// never reaches a closed store and its last change still reaches the
	// export (deferred after exp.Close and st.Close, so it runs before them).
	// Any other goroutine that reads the store (e.g. a debounced badge
	// refresh) must be stopped by cancel() and joined here too.
	defer func() {
		cancel()
		sched.Wait()
		svc.waitBriefs() // a morning brief waiting for its summary
		pushCtl.wait()   // the reconciler and the control listener
		meet.wait()      // stops (and queues) a recording, joins a transcription
		syncCtl.Stop()   // joins the opener and the engine's cycle in flight
		badges.Stop()    // joins a refresh in flight, closes the taskbar window
		if mail != nil {
			mail.wait() // a poll in flight writes to the store
		}
		if cal != nil {
			cal.wait()
		}
	}()

	win = newWindows(app)
	replies.mode, replies.show = win.CaptureMode, win.ShowReply
	hk := hotkey.NewManager(hotkey.Platform(captureFlag), win.ShowCapture)
	// Each registration's press runs on its own goroutine (pumpPresses),
	// never the main thread, and carries that combo's keys.
	rhk := hotkey.NewManager(replyRegistrar(hotkey.Platform(replyFlag), replies.Press), nil)
	// On the way out: no hotkey can start a grab, a grab in flight hands
	// off its clipboard restore, and the restore finishes before the
	// process exits.
	defer func() {
		hk.Close()
		rhk.Close()
		replies.Stop(replyStopTimeout)
		grab.Wait()
	}()

	svc = NewService(Deps{
		Core:        c,
		Windows:     win,
		Hotkey:      hk,
		ReplyHotkey: rhk,
		Autostart: func(on bool) error {
			exe, err := os.Executable()
			if err != nil {
				return fmt.Errorf("autostart: %w", err)
			}
			return autostart.Set(on, exe)
		},
		Export:        exp.Trigger,
		StatusChanged: func() { badges.StatusChanged() },
		Emit:          func(name string, data any) { emit(name, data) },
		OpenURL:       app.Browser.OpenURL,
		Sync:          syncCtl,
		Push:          pushCtl,
		DataDir:       lay.Root,
		Life:          ctx,
		Restart:       func() { RequestRestart(); app.Quit() },
	})
	app.RegisterService(application.NewService(svc))
	// Recurring reminders not marked done move on to their latest occurrence
	// before each plan (ruling R15); the scheduler wakes at the next one.
	sched.SetBeforePlan(svc.advanceRecurring)
	vs := registerVoice(app, win, lay.Voice())
	// Reads classic Outlook only while a source is switched on and Outlook
	// is already running; never starts it.
	ol := outlook.New() // the one COM thread, shared by the mail watch and the calendar
	aiSvc := registerAI(app, lay.AI(), c.Item, svc.dayLines)
	// The morning brief's body is the model's day summary when AI is ready
	// with Summaries on (ErrUnavailable otherwise: the counts).
	svc.d.BriefSummary = aiSvc.m.SummarizeDay
	mail = newMailService(c, svc, ol, func(name string, data any) { emit(name, data) })
	mail.w.SetAI(aiPromises{aiSvc.m}) // the model checks promises when installed and on
	cal = newCalendarService(c, svc, ol, func(name string, data any) { emit(name, data) })
	svc.d.Meetings = cal.w // My day's meetings
	app.RegisterService(application.NewService(cal))
	app.RegisterService(application.NewService(mail))
	// Meeting notes after local AI (registered above): services shut down in
	// reverse, so a meeting being summarized stops (and retries next start)
	// before the AI engine does.
	meet = registerMeeting(app, c, svc, vs.m, aiSvc.m, lay.Meeting(), func() { badges.StatusChanged() })
	win.onAlertsClosed = svc.alertsClosed
	// A settings window closed while recording a hotkey must not leave the
	// global hotkey released.
	win.onSettingsClosed = func() { svc.SetHotkeyRecording(false) }

	c.OnChange(func() {
		sched.Kick()
		exp.Trigger()
		emit(EventItemsChanged)
		badges.Changed() // also on a settings save
		syncCtl.Kick()
		pushCtl.changed()
	})

	tray = app.SystemTray.New()
	setTrayIcons(tray, opts)
	tray.SetTooltip(appName)
	tray.SetMenu(trayMenu(app, win, vs))
	tray.OnClick(func() { go win.OpenList("") })
	badges = newBadgeWiring(badgeDeps{
		Count: c.PendingCount,
		Show: func() bool {
			s, err := c.Settings()
			return err != nil || s.ShowPendingCount
		},
		HotkeyErr:      func() string { return svc.Status().HotkeyErr },
		ReplyHotkeyErr: func() string { return svc.Status().ReplyHotkeyErr },
		Icons:          trayIcons{opts.TrayIconLight, opts.TrayIconDark, opts.TrayIconTemplate},
		Tray:           wailsBadgeTray{app, tray},
		Debounce:       badgeDebounce,
		Sync:           syncCtl.Status,
		Meeting:        meet.tooltip,
	})

	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		s, err := c.Settings()
		if err != nil {
			log.Printf("settings: %v", err)
		} else {
			if err := hk.Set(s.Hotkey); err != nil {
				log.Printf("hotkey %s: %v", s.Hotkey, err)
			}
			if err := rhk.Set(s.ReplyHotkey); err != nil {
				log.Printf("reply hotkey %s: %v", s.ReplyHotkey, err)
			}
			syncAutostart(s.Autostart)
		}
		replies.Start(app.Context())
		badges.Start(newTaskbar(func() {
			if app.Context().Err() != nil {
				return // shutting down: the windows are being torn down
			}
			launches.Do(win.Activate)
		}))
		sweepAttachments(c)
		sched.Start(ctx)
		syncCtl.Start(ctx)
		pushCtl.start(ctx)
		mail.start(ctx)
		cal.start(ctx)
		meet.start(ctx)
		// Bring the export up to date with the database at startup (it may
		// be missing, or older than changes made by an earlier run).
		exp.Trigger()
		launches.Ready()
		if a := parseLaunch(opts.Args); a != launchNone {
			go launch(a)
		}
	})

	return app.Run()
}

func trayMenu(app *application.App, win *wailsWindows, vs *VoiceService) *application.Menu {
	menu := app.NewMenu()
	menu.Add("Open List").OnClick(func(*application.Context) { go win.OpenList("") })
	menu.Add("Settings").OnClick(func(*application.Context) { go win.OpenSettings() })
	addWakeTray(menu, win, vs)
	menu.AddSeparator()
	menu.Add("Quit").OnClick(func(*application.Context) { app.Quit() })
	return menu
}
