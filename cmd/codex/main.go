package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"os"
	"strings"

	"pubkey-quest/cmd/codex/charactereditor"
	"pubkey-quest/cmd/codex/config"
	"pubkey-quest/cmd/codex/imagegen"
	"pubkey-quest/cmd/codex/itemeditor"
	"pubkey-quest/cmd/codex/migration"
	"pubkey-quest/cmd/codex/openai"
	"pubkey-quest/cmd/codex/pixellab"
	"pubkey-quest/cmd/codex/sfx"
	"pubkey-quest/cmd/codex/staging"
	"pubkey-quest/cmd/codex/systemseditor"
	"pubkey-quest/cmd/codex/validation"
	"pubkey-quest/cmd/codex/wiki"
	gamecharacter "pubkey-quest/cmd/server/game/character"
	"pubkey-quest/cmd/server/game/savecodec"
	"pubkey-quest/types"

	"github.com/gorilla/mux"
)

var editor *itemeditor.Editor
var charEditor *charactereditor.Editor
var sysEditor *systemseditor.Editor
var cfg *config.Config

// Version is set at build time via ldflags
var Version = "dev"

func main() {
	// Command-line flags
	migrateFlag := flag.Bool("migrate", false, "Run database migration and exit")
	validateFlag := flag.Bool("validate", false, "Run game data validation and exit")
	checkSchemaFlag := flag.Bool("check-schema", false, "Run POI/encounter/quest draft schema check and exit")
	checkConnectionsFlag := flag.Bool("check-connections", false, "Validate city↔environment world connectivity and exit")
	formatSchemaFlag := flag.Bool("format-schema", false, "Pretty-print POI/encounter/quest draft JSON files and exit")
	fixSchemaFlag := flag.Bool("fix-schema", false, "Apply legacy one-shot transforms to draft JSON (deprecated) and exit")
	cleanupEffectsFlag := flag.Bool("cleanup-effects", false, "Migrate effects to new schema and exit")
	dryRunFlag := flag.Bool("dry-run", false, "When used with cleanup flags, preview changes without modifying files")
	versionFlag := flag.Bool("version", false, "Print version and exit")
	generateImagesFlag := flag.String("generate-images", "", "Generate sprite candidates from a batch spec JSON and exit (dev tool)")
	badgeArtFlag := flag.String("badge-art", "", "Publish approved badge candidates as web images and exit: id=v1[,id=v2…] (docs/draft/badges.md)")
	configFlag := flag.String("config", "", "Path to config file (default: ./codex-config.yml)")
	decodeSaveFlag := flag.String("decode-save", "", "Print a save (compact, a signed save event, or a disk save file) as a readable character sheet and exit")
	wikiFlag := flag.String("wiki", "", "Generate the Gollum wiki's reference pages from game-data into this wiki repo checkout and exit")
	renderSfxFlag := flag.Bool("render-sfx", false, "Render game-data/systems/sfx.json into www/res/sfx (the sound effects) and exit")
	wikiBaseFlag := flag.String("wiki-base", "/wiki", "With -wiki: the path the wiki is served under (gollum --base-path)")
	flag.Parse()

	if *decodeSaveFlag != "" {
		os.Exit(decodeSave(*decodeSaveFlag))
	}

	if *wikiFlag != "" {
		fmt.Printf("📖 Generating wiki pages into %s...\n", *wikiFlag)
		res, err := wiki.Generate(wiki.Options{DataDir: "game-data", ImageDir: "www/res/img", OutDir: *wikiFlag, BasePath: *wikiBaseFlag})
		if err != nil {
			fmt.Printf("❌ Wiki generation failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("✅ Wrote %d pages, %d images; removed %d stale pages\n", res.Pages, res.Images, res.Removed)
		os.Exit(0)
	}

	if *renderSfxFlag {
		res, err := sfx.Render(sfx.DataPath, sfx.OutDir)
		if err != nil {
			fmt.Printf("❌ Sound render failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("✅ Sounds: %d written, %d unchanged, %d removed\n", res.Written, res.Unchanged, res.Removed)
		os.Exit(0)
	}

	if *versionFlag {
		fmt.Printf("codex %s\n", Version)
		os.Exit(0)
	}

	if *checkSchemaFlag {
		fmt.Println("🔍 Running schema check on POI/encounter/quest drafts...")
		res, err := validation.ValidateSchema(validation.SchemaDirs{})
		if err != nil {
			fmt.Printf("❌ Schema check failed to run: %v\n", err)
			os.Exit(1)
		}
		for _, line := range res.OKFiles {
			fmt.Println(line)
		}
		if len(res.ShapeErrors) > 0 {
			fmt.Println()
			for _, e := range res.ShapeErrors {
				fmt.Println(e)
			}
			fmt.Printf("\n%d file(s) failed strict shape check\n", len(res.ShapeErrors))
			os.Exit(1)
		}
		fmt.Println("\nshape check passed; running reference + skill check...")
		for _, block := range res.RefErrors {
			fmt.Println()
			fmt.Println(block)
		}
		for _, block := range res.RefWarnings {
			fmt.Println()
			fmt.Println(block)
		}
		if len(res.RefErrors) > 0 || len(res.RefWarnings) > 0 {
			fmt.Printf("\n%d reference/skill error block(s); %d NPC-needs-creating warning block(s)\n",
				len(res.RefErrors), len(res.RefWarnings))
		}
		if len(res.RefErrors) > 0 {
			os.Exit(1)
		}
		if len(res.RefWarnings) > 0 {
			fmt.Println("⚠️  schema check passed with NPC TODO warnings")
			os.Exit(0)
		}
		fmt.Println("✅ all reference and skill checks passed")
		os.Exit(0)
	}

	if *checkConnectionsFlag {
		fmt.Println("🗺️  Validating world connectivity (city districts ↔ environments)...")
		res, err := validation.ValidateConnections()
		if err != nil {
			fmt.Printf("❌ Connectivity check failed to run: %v\n", err)
			os.Exit(1)
		}
		for _, w := range res.Warnings {
			fmt.Printf("⚠️  %s\n", w)
		}
		for _, e := range res.Errors {
			fmt.Printf("❌ %s\n", e)
		}
		fmt.Printf("\nChecked %d districts across %d environments — %d error(s), %d warning(s)\n",
			res.Districts, res.Environments, len(res.Errors), len(res.Warnings))
		if len(res.Errors) > 0 {
			os.Exit(1)
		}
		fmt.Println("✅ world connectivity is consistent")
		os.Exit(0)
	}

	if *formatSchemaFlag {
		fmt.Println("🔧 Formatting POI/encounter/quest draft JSON...")
		res, err := validation.FormatSchemaDirs()
		if err != nil {
			fmt.Printf("❌ Format failed: %v\n", err)
			os.Exit(1)
		}
		for _, f := range res.Failures {
			fmt.Println(f)
		}
		fmt.Printf("formatted %d file(s)\n", len(res.Formatted))
		if len(res.Failures) > 0 {
			os.Exit(1)
		}
		os.Exit(0)
	}

	if *fixSchemaFlag {
		fmt.Println("⚠️  Running one-shot schema fix (deprecated)...")
		res, err := validation.FixSchemaDirs()
		if err != nil {
			fmt.Printf("❌ Fix failed: %v\n", err)
			os.Exit(1)
		}
		for _, p := range res.Fixed {
			fmt.Printf("fixed %s\n", p)
		}
		for _, f := range res.Failures {
			fmt.Println(f)
		}
		fmt.Printf("fixed %d file(s); %d failure(s)\n", len(res.Fixed), len(res.Failures))
		if len(res.Failures) > 0 {
			os.Exit(1)
		}
		os.Exit(0)
	}

	// Handle cleanup-effects flag (no config required)
	if *cleanupEffectsFlag {
		dryRun := *dryRunFlag
		if dryRun {
			fmt.Println("🔍 Running effects cleanup (DRY RUN - no files will be modified)...")
		} else {
			fmt.Println("🔧 Running effects cleanup...")
		}

		result, err := validation.CleanupEffects(dryRun)
		if err != nil {
			fmt.Printf("❌ Cleanup failed: %v\n", err)
			os.Exit(1)
		}

		// Print results
		fmt.Printf("\n📊 Cleanup Results:\n")
		fmt.Printf("   Files processed: %d\n", result.FilesProcessed)
		fmt.Printf("   Files modified: %d\n", result.FilesModified)
		fmt.Printf("   Total changes: %d\n", len(result.Changes))

		if len(result.Changes) > 0 {
			fmt.Printf("\n📋 Changes:\n")
			for _, change := range result.Changes {
				icon := "ℹ️"
				switch change.Type {
				case "added":
					icon = "➕"
				case "removed":
					icon = "➖"
				case "fixed":
					icon = "🔧"
				case "reordered":
					icon = "📐"
				}
				fmt.Printf("   %s [%s] %s: %s\n", icon, change.File, change.Field, change.Message)
			}
		}

		if dryRun {
			fmt.Println("\n⚠️  This was a DRY RUN. No files were modified.")
			fmt.Println("   Run without --dry-run to apply changes.")
		} else {
			fmt.Println("\n✅ Cleanup completed!")
		}
		os.Exit(0)
	}

	// Handle validate flag (no config required)
	if *validateFlag {
		fmt.Println("🔍 Running game data validation...")
		result, err := validation.ValidateAll()
		if err != nil {
			fmt.Printf("❌ Validation failed to run: %v\n", err)
			os.Exit(1)
		}

		// Print results
		fmt.Printf("\n📊 Validation Results:\n")
		fmt.Printf("   Files scanned: %d\n", result.Stats.TotalFiles)
		fmt.Printf("   Errors: %d\n", result.Stats.ErrorCount)
		fmt.Printf("   Warnings: %d\n", result.Stats.WarningCount)

		if len(result.Issues) > 0 {
			fmt.Printf("\n📋 Issues:\n")
			for _, issue := range result.Issues {
				prefix := "⚠️"
				if issue.Type == "error" {
					prefix = "❌"
				} else if issue.Type == "info" {
					prefix = "ℹ️"
				}
				fmt.Printf("   %s [%s] %s: %s\n", prefix, issue.Category, issue.File, issue.Message)
			}
		}

		if result.Stats.ErrorCount > 0 {
			fmt.Printf("\n❌ Validation failed with %d error(s)\n", result.Stats.ErrorCount)
			os.Exit(1)
		}

		fmt.Println("\n✅ Validation passed!")
		os.Exit(0)
	}

	// Handle migration flag (no config required)
	if *migrateFlag {
		fmt.Println("🔄 Running database migration...")
		dbPath := "./www/game.db"

		err := migration.Migrate(dbPath, func(status migration.Status) {
			if status.Progress > 0 {
				fmt.Printf("  %s (%d/%d)\n", status.Message, status.Progress, status.Total)
			} else {
				fmt.Printf("  %s\n", status.Message)
			}
		})

		if err != nil {
			fmt.Printf("❌ Migration failed: %v\n", err)
			os.Exit(1)
		}

		fmt.Println("✅ Migration completed successfully!")
		os.Exit(0)
	}

	// Load configuration (required for web server)
	var err error
	cfg, err = config.Load(*configFlag)
	if err != nil {
		log.Fatalf("❌ Failed to load config: %v", err)
	}
	if cfg == nil {
		log.Fatal("❌ codex-config.yml not found")
	}

	// Initialize item editor
	editor = itemeditor.New()
	editor.Config = cfg

	if err := editor.LoadItems(); err != nil {
		log.Fatal(err)
	}

	// Initialize PixelLab if API key is configured
	if cfg.PixelLab.APIKey != "" {
		editor.PixelLabClient = pixellab.NewClient(cfg.PixelLab.APIKey)
		log.Printf("✅ PixelLab client initialized")
	}

	// Approved badge art → the full image and thumbs a badge definition links.
	if *badgeArtFlag != "" {
		failed := false
		for _, pick := range strings.Split(*badgeArtFlag, ",") {
			id, cand, ok := strings.Cut(strings.TrimSpace(pick), "=")
			if !ok {
				fmt.Printf("❌ %q: want id=v1\n", pick)
				failed = true
				continue
			}
			files, err := imagegen.PublishBadge(imagegen.BadgeDir, id, cand)
			if err != nil {
				fmt.Printf("❌ %s: %v\n", id, err)
				failed = true
				continue
			}
			fmt.Printf("✅ %s ← %s: %s\n", id, cand, strings.Join(files, ", "))
		}
		if failed {
			os.Exit(1)
		}
		os.Exit(0)
	}

	// Standalone image-generation batch (dev tool): generate candidates and exit.
	if *generateImagesFlag != "" {
		spec, err := imagegen.ReadSpec(*generateImagesFlag)
		if err != nil {
			fmt.Printf("❌ %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("🎨 Generating candidates from %s...\n", *generateImagesFlag)
		switch spec.Provider {
		case "openai":
			if cfg.OpenAI.APIKey == "" {
				log.Fatal("❌ openai.api_key not configured — cannot generate scenes")
			}
			err = imagegen.RunOpenAIBatch(openai.NewClient(cfg.OpenAI.APIKey), spec)
		case "", "pixellab":
			if editor.PixelLabClient == nil {
				log.Fatal("❌ pixellab.api_key not configured — cannot generate images")
			}
			err = imagegen.RunBatch(editor.PixelLabClient, spec)
		default:
			log.Fatalf("❌ unknown provider %q (pixellab | openai)", spec.Provider)
		}
		if err != nil {
			fmt.Printf("❌ %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	// Initialize character editor
	charEditor = charactereditor.NewEditor(cfg)
	if err := charEditor.LoadAll(); err != nil {
		log.Printf("⚠️ Warning: Failed to load character data: %v", err)
	} else {
		log.Printf("✅ Character editor initialized")
	}

	// Initialize systems editor
	sysEditor = systemseditor.NewEditor(cfg)
	if err := sysEditor.LoadAll(); err != nil {
		log.Printf("⚠️ Warning: Failed to load systems data: %v", err)
	} else {
		log.Printf("✅ Systems editor initialized with %d effects", len(sysEditor.Effects))
	}

	// Initialize staging system
	staging.SetConfig(cfg)
	staging.Manager.StartCleanupRoutine()
	log.Printf("✅ Staging system initialized")

	r := mux.NewRouter()

	// Home page
	r.HandleFunc("/", handleHome).Methods("GET")

	// Starting Gear editor routes
	r.HandleFunc("/tools/starting-gear-editor", handleStartingGearEditor).Methods("GET")
	r.HandleFunc("/api/character-data", charEditor.HandleGetAllData).Methods("GET")
	r.HandleFunc("/api/character-data/starting-gear", charEditor.HandleGetStartingGear).Methods("GET")
	r.HandleFunc("/api/character-data/starting-gear", charEditor.HandleSaveStartingGear).Methods("PUT")
	r.HandleFunc("/api/character-data/base-hp", charEditor.HandleGetOtherFile("base-hp")).Methods("GET")
	r.HandleFunc("/api/character-data/base-hp", charEditor.HandleSaveOtherFile("base-hp")).Methods("PUT")
	r.HandleFunc("/api/character-data/starting-gold", charEditor.HandleGetOtherFile("starting-gold")).Methods("GET")
	r.HandleFunc("/api/character-data/starting-gold", charEditor.HandleSaveOtherFile("starting-gold")).Methods("PUT")
	r.HandleFunc("/api/character-data/generation-weights", charEditor.HandleGetOtherFile("generation-weights")).Methods("GET")
	r.HandleFunc("/api/character-data/generation-weights", charEditor.HandleSaveOtherFile("generation-weights")).Methods("PUT")
	r.HandleFunc("/api/character-data/introductions", charEditor.HandleGetOtherFile("introductions")).Methods("GET")
	r.HandleFunc("/api/character-data/introductions", charEditor.HandleSaveOtherFile("introductions")).Methods("PUT")
	r.HandleFunc("/api/character-data/starting-locations", charEditor.HandleGetOtherFile("starting-locations")).Methods("GET")
	r.HandleFunc("/api/character-data/starting-locations", charEditor.HandleSaveOtherFile("starting-locations")).Methods("PUT")
	r.HandleFunc("/api/character-data/starting-spells", charEditor.HandleGetOtherFile("starting-spells")).Methods("GET")
	r.HandleFunc("/api/character-data/starting-spells", charEditor.HandleSaveOtherFile("starting-spells")).Methods("PUT")

	// Systems editor routes
	r.HandleFunc("/tools/systems-editor", sysEditor.HandlePage).Methods("GET")
	r.HandleFunc("/api/systems-data", sysEditor.HandleGetSystemsData).Methods("GET")
	r.HandleFunc("/api/effects", sysEditor.HandleGetEffects).Methods("GET")
	r.HandleFunc("/api/effects", sysEditor.HandleCreateEffect).Methods("POST")
	r.HandleFunc("/api/effects/{id}", sysEditor.HandleSaveEffect).Methods("PUT")
	r.HandleFunc("/api/effects/{id}", sysEditor.HandleDeleteEffect).Methods("DELETE")
	r.HandleFunc("/api/effect-types", sysEditor.HandleGetEffectTypes).Methods("GET")
	r.HandleFunc("/api/effect-types", sysEditor.HandleSaveEffectTypes).Methods("PUT")
	r.HandleFunc("/api/systems/encumbrance", sysEditor.HandleSaveEncumbrance).Methods("PUT")
	r.HandleFunc("/api/systems/skills", sysEditor.HandleSaveSkills).Methods("PUT")
	r.HandleFunc("/api/systems/travel-config", sysEditor.HandleSaveTravelConfig).Methods("PUT")

	// Item editor routes
	r.HandleFunc("/tools/item-editor", editor.HandleItemEditor).Methods("GET")
	r.HandleFunc("/api/items", editor.HandleGetItems).Methods("GET")
	r.HandleFunc("/api/items/{filename}", editor.HandleGetItem).Methods("GET")
	r.HandleFunc("/api/items/{filename}", editor.HandleSaveItem).Methods("PUT")
	r.HandleFunc("/api/items/{filename}", editor.HandleDeleteItem).Methods("DELETE")
	r.HandleFunc("/api/validate", editor.HandleValidate).Methods("GET")
	r.HandleFunc("/api/types", editor.HandleGetTypes).Methods("GET")
	r.HandleFunc("/api/tags", editor.HandleGetTags).Methods("GET")
	r.HandleFunc("/api/refactor/preview", editor.HandleRefactorPreview).Methods("POST")
	r.HandleFunc("/api/refactor/apply", editor.HandleRefactorApply).Methods("POST")
	r.HandleFunc("/api/balance", editor.HandleGetBalance).Methods("GET")
	r.HandleFunc("/api/items/{filename}/generate-image", editor.HandleGenerateImage).Methods("POST")
	r.HandleFunc("/api/items/{filename}/image", editor.HandleGetImage).Methods("GET")
	r.HandleFunc("/api/items/{filename}/accept-image", editor.HandleAcceptImage).Methods("POST")
	// Sprite upload + candidate gallery (upload-only editor path; PixelLab is separate)
	r.HandleFunc("/api/items/{filename}/upload-image", editor.HandleUploadImage).Methods("POST")
	r.HandleFunc("/api/items/{filename}/candidates", editor.HandleListCandidates).Methods("GET")
	r.HandleFunc("/api/items/{filename}/accept-candidate", editor.HandleAcceptCandidate).Methods("POST")
	r.HandleFunc("/api/items/{filename}/candidates/{name}", editor.HandleDeleteCandidate).Methods("DELETE")

	// Database migration routes
	r.HandleFunc("/tools/database-migration", handleDatabaseMigration).Methods("GET")
	r.HandleFunc("/api/migrate/start", handleMigrateStart).Methods("POST")
	r.HandleFunc("/api/migrate/status", handleMigrateStatus).Methods("GET")

	// Validation routes
	r.HandleFunc("/tools/validation", handleValidationTool).Methods("GET")
	r.HandleFunc("/api/validation/run", handleValidationRun).Methods("POST")
	r.HandleFunc("/api/validation/cleanup", handleCleanupRun).Methods("POST")
	r.HandleFunc("/api/validation/item/{itemId}", handleValidateOneItem).Methods("GET")
	r.HandleFunc("/api/validation/schema", handleValidationSchema).Methods("POST")

	// Staging routes
	r.HandleFunc("/api/staging/init", staging.HandleStagingInit).Methods("POST")
	r.HandleFunc("/api/staging/changes", staging.HandleGetStagingChanges).Methods("GET")
	r.HandleFunc("/api/staging/submit", staging.HandleStagingSubmit).Methods("POST")
	r.HandleFunc("/api/staging/clear", staging.HandleStagingClear).Methods("DELETE")
	r.HandleFunc("/api/staging/mode", staging.HandleGetMode).Methods("GET")

	// Static files - serve from main www directory (running from root)
	r.PathPrefix("/www/").Handler(http.StripPrefix("/www/", http.FileServer(http.Dir("www"))))
	r.PathPrefix("/game-res/").Handler(http.StripPrefix("/game-res/", http.FileServer(http.Dir("www/res"))))

	// CODEX built assets - served from www/dist/codex/
	r.PathPrefix("/dist/codex/").Handler(http.StripPrefix("/dist/codex/", http.FileServer(http.Dir("www/dist/codex"))))

	// CODEX resources (if any static files in res/)
	r.PathPrefix("/codex-res/").Handler(http.StripPrefix("/codex-res/", http.FileServer(http.Dir("cmd/codex/res"))))

	port := fmt.Sprintf(":%d", cfg.Server.Port)
	fmt.Println("🎯 CODEX - Content Organization & Data Entry eXperience")
	fmt.Printf("🚀 Server starting on http://localhost%s\n", port)

	log.Fatal(http.ListenAndServe(port, r))
}

// HomeData holds data for the home page template
type HomeData struct {
	IsStaging bool
	Version   string
}

// Home page handler
func handleHome(w http.ResponseWriter, r *http.Request) {
	mode := staging.DetectMode(r, cfg)

	tmpl, err := template.ParseFiles("cmd/codex/html/home.html")
	if err != nil {
		http.Error(w, "Failed to load template", http.StatusInternalServerError)
		log.Printf("❌ Template error: %v", err)
		return
	}

	data := HomeData{
		IsStaging: mode == staging.ModeStaging,
		Version:   Version,
	}

	if err := tmpl.Execute(w, data); err != nil {
		http.Error(w, "Failed to render template", http.StatusInternalServerError)
		log.Printf("❌ Template execution error: %v", err)
	}
}

// Database migration handlers
var migrationStatus migration.Status
var migrationRunning bool

func handleDatabaseMigration(w http.ResponseWriter, r *http.Request) {
	http.ServeFile(w, r, "cmd/codex/html/database-migration.html")
}

func handleMigrateStart(w http.ResponseWriter, r *http.Request) {
	if migrationRunning {
		http.Error(w, "Migration already in progress", http.StatusConflict)
		return
	}

	migrationRunning = true
	go func() {
		defer func() { migrationRunning = false }()

		dbPath := "./www/game.db"
		err := migration.Migrate(dbPath, func(status migration.Status) {
			migrationStatus = status
		})

		if err != nil {
			migrationStatus = migration.Status{
				Step:  "error",
				Error: err.Error(),
			}
		}
	}()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "started"})
}

func handleMigrateStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(migrationStatus)
}

// Validation handlers
func handleValidationTool(w http.ResponseWriter, r *http.Request) {
	http.ServeFile(w, r, "cmd/codex/html/validation.html")
}

func handleValidationRun(w http.ResponseWriter, r *http.Request) {
	result, err := validation.ValidateAll()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(result)
}

func handleValidateOneItem(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	itemID := vars["itemId"]

	issues, err := validation.ValidateOneItem(itemID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	// Calculate stats
	errorCount := 0
	warningCount := 0
	for _, issue := range issues {
		if issue.Type == "error" {
			errorCount++
		} else if issue.Type == "warning" {
			warningCount++
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"issues":        issues,
		"error_count":   errorCount,
		"warning_count": warningCount,
		"valid":         errorCount == 0,
	})
}

func handleValidationSchema(w http.ResponseWriter, r *http.Request) {
	res, err := validation.ValidateSchema(validation.SchemaDirs{})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(res)
}

func handleCleanupRun(w http.ResponseWriter, r *http.Request) {
	// Check for dry_run parameter
	dryRun := r.URL.Query().Get("dry_run") == "true"

	result, err := validation.CleanupAllItems(dryRun)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(result)
}

// Starting Gear editor handler
func handleStartingGearEditor(w http.ResponseWriter, r *http.Request) {
	http.ServeFile(w, r, "cmd/codex/html/starting-gear-editor.html")
}

// decodeSave is the save inspector (docs/draft/relay-saves-plan.md §4): it
// reads any form of a save and prints it as a character sheet, with the size
// of its compact relay form.
func decodeSave(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Println("❌", err)
		return 1
	}
	save, compact, err := savecodec.ParseAny(data)
	if err != nil {
		fmt.Println("❌ Couldn't read that save:", err)
		return 1
	}
	var levelOf func(int) int
	if raw, err := os.ReadFile("game-data/systems/advancement.json"); err == nil {
		var adv []types.AdvancementEntry
		if json.Unmarshal(raw, &adv) == nil {
			levelOf = func(xp int) int { return gamecharacter.GetLevelFromXP(xp, adv) }
		}
	}
	fmt.Print(savecodec.Describe(save, levelOf))
	fmt.Println()
	fmt.Printf("📦 Compact relay form: %d bytes (format v%d)", len(compact), savecodec.Version)
	fmt.Println()
	return 0
}
