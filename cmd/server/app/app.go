package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"pubkey-quest/cmd/server/auth"
	"pubkey-quest/cmd/server/db"
	"pubkey-quest/cmd/server/dm"
	"pubkey-quest/cmd/server/game/character"
	"pubkey-quest/cmd/server/game/discovery"
	"pubkey-quest/cmd/server/game/events"
	"pubkey-quest/cmd/server/game/quest"
	"pubkey-quest/cmd/server/presence"
	"pubkey-quest/cmd/server/session"
	"pubkey-quest/cmd/server/stats"
	"pubkey-quest/cmd/server/utils"
	"pubkey-quest/cmd/server/world"
)

// Init initializes all application services
func Init() {
	if err := db.InitDatabase(); err != nil {
		log.Fatalf("Failed to initialize database: %v", err)
	}

	if err := auth.InitializeGrainClient(&utils.AppConfig); err != nil {
		log.Fatalf("Failed to initialize Grain client: %v", err)
	}

	// Lifetime stats for badges and highscores, counted at each kept save.
	stats.Enabled = utils.AppConfig.Stats.Enabled
	if stats.Enabled {
		log.Println("✅ Stats store on (data/stats)")
	}

	// The Dungeon Master: the server's own Nostr identity (docs/draft/server-stats.md §6).
	if _, _, ok, err := utils.AppConfig.DM.DMKey(); err != nil {
		log.Fatalf("❌ Dungeon Master: %v", err)
	} else if ok {
		log.Printf("✅ Dungeon Master: %s", utils.AppConfig.DM.Npub)
		// On official he signs badges and scores; anywhere else he doesn't.
		dm.Init()
	}

	// Wire the event-recorder consumers: the quest objective tracker advances
	// active quests from gameplay events, and the discovery reward grants XP for
	// reaching new places. Both need the advancement table for level-ups.
	if adv, err := character.LoadAdvancement(db.GetDB()); err != nil {
		log.Printf("⚠️ event consumers: failed to load advancement: %v", err)
	} else {
		events.Subscribe(quest.Consumer(db.GetQuestByID, adv))
		events.Subscribe(discovery.XPConsumer(adv))
		log.Println("✅ Quest tracker + discovery rewards registered")
	}

	// Crash resilience: periodically snapshot active sessions so an unexpected
	// server death doesn't eat unsaved progress (restored on next load).
	// The shared ground, as it was left before the restart (kept with the journals).
	world.LoadWorldGround()
	session.StartJournalLoop(2 * time.Minute)

	// Presence: forget players who've been gone a while.
	presence.StartPruner()

	log.Println("✅ All services initialized")
}

// Shutdown cleans up all application services
func Shutdown() {
	// Snapshot active sessions so a clean restart can recover in-progress
	// play, and the shared ground with them.
	session.JournalAllSessions()
	db.Close()
	auth.ShutdownGrainClient()
	log.Println("✅ All services shut down")
}

// Start starts the HTTP server. Every request passes the identity gate first, so
// player-state routes only answer for the logged-in player's own npub.
func Start(mux *http.ServeMux) {
	port := utils.AppConfig.Server.Port
	fmt.Printf("Server running on http://localhost:%d\n", port)
	// Timeouts so a slow or stalled connection can't hold the server: headers
	// must arrive promptly, and a response may take a while (publishing a
	// save waits on relays for up to 20 s).
	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", port),
		Handler:           auth.RateLimit(auth.KeepLogin(auth.LaunchGate(auth.RequireIdentity(session.SerializeRequests(mux))))),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	// A stop (systemd's SIGTERM, Ctrl+C) stops taking requests and lets the
	// ones in flight finish, then returns for Shutdown to journal the
	// sessions and keep the ground. A second signal ends it at once.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	if err := serve(srv, srv.ListenAndServe, stop, drainTimeout); err != nil {
		log.Fatalf("Server failed: %v", err)
	}
}

// serve runs listen until a signal on stop, then drains requests in flight
// for up to drain and returns nil. A listen error is returned.
func serve(srv *http.Server, listen func() error, stop chan os.Signal, drain time.Duration) error {
	failed := make(chan error, 1)
	go func() { failed <- listen() }()
	select {
	case err := <-failed:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case sig := <-stop:
		signal.Stop(stop)
		signal.Reset(os.Interrupt, syscall.SIGTERM)
		log.Printf("🔄 %v: finishing requests, then saving the sessions and the ground", sig)
		ctx, cancel := context.WithTimeout(context.Background(), drain)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			log.Printf("⚠️ Requests still running after %s, closing them: %v", drain, err)
			srv.Close()
		}
		return nil
	}
}

// drainTimeout is how long a stop waits for requests in flight (publishing a
// save waits on relays for up to 20 s). With the journals after it, a stop
// stays well inside systemd's default 90 s.
const drainTimeout = 30 * time.Second
