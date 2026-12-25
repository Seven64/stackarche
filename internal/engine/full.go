package engine

// Benutzte Pakete.
import (
	"context"       // Abbruch und Fristen weitergeben
	"encoding/json" // JSON lesen und schreiben
	"errors"        // Fehler erkennen und verbinden
	"time"          // Uhrzeit und Dauer

	"github.com/Seven64/stackarche/internal/model" // gemeinsame Datentypen
	"github.com/Seven64/stackarche/internal/store" // Datenbank
)

// FullItem ist ein Projekt einer Vollwiederherstellung.
type FullItem struct {
	Project  string `json:"project"`  // Projekt
	Snapshot string `json:"snapshot"` // gewählter Snapshot
}

// FullRequest stellt viele Projekte in einem Durchgang wieder her.
type FullRequest struct {
	Target  string        `json:"target"`  // Kennung des Ziels
	Items   []FullItem    `json:"items"`   // Projekte mit Snapshot
	PathMap []PathMapping `json:"pathMap"` // umgeleitete Ordner
	Safety  bool          `json:"safety"`  // vorher Sicherheits-Snapshots
	Start   bool          `json:"start"`   // Container danach starten
}

// single macht daraus die Wiederherstellung eines einzelnen Projekts mit allen Teilen. Datenbank-Exporte
// bleiben außen vor, denn die Daten selbst kommen ja zurück.
func (r FullRequest) single(i FullItem) RestoreRequest {
	return RestoreRequest{
		Target: r.Target, Snapshot: i.Snapshot, Config: true, Images: true, Containers: true, Data: true,
		PathMap: r.PathMap, Safety: r.Safety, Start: r.Start,
	}
}

// LatestPerProject wählt den neuesten normalen Snapshot jedes Projekts.
func LatestPerProject(list []model.Snapshot) []model.Snapshot {
	seen := map[string]bool{}
	out := []model.Snapshot{}
	for _, s := range list { // neueste zuerst
		// Sicherheits-Snapshots und schon gefundene Projekte überspringen.
		if s.Safety || seen[s.ProjectID] {
			continue
		}
		seen[s.ProjectID] = true
		out = append(out, s)
	}
	return out
}

// PreviewFull zeigt für jedes Projekt eine Vorschau. Ein Fehler bei einem verdeckt die anderen nicht.
func (e *Engine) PreviewFull(ctx context.Context, target model.Target, req FullRequest) []Preview {
	out := []Preview{}
	for _, i := range req.Items {
		p, err := e.Preview(ctx, target, req.single(i))
		p.Project = i.Project
		// Fehler als „nicht möglich“ mit Begründung anzeigen.
		if err != nil {
			p.Blocked = true
			p.Warnings = append(p.Warnings, err.Error())
			p.Items = []PreviewItem{}
		}
		out = append(out, p)
	}
	return out
}

// StartFull reiht eine Vollwiederherstellung ein. Ein fehlgeschlagenes Projekt hält die anderen nicht auf.
func (e *Engine) StartFull(req FullRequest) (model.Run, error) {
	// Ziel laden und prüfen, ob überhaupt etwas ausgewählt ist.
	target, err := e.Target(req.Target)
	if err != nil {
		return model.Run{}, err
	}
	if len(req.Items) == 0 {
		return model.Run{}, e.errorf("Kein Projekt ausgewählt", "No project selected")
	}
	return e.submit(model.Run{Kind: "full-restore", Title: target.Name, Trigger: "manual"}, func(t *task) error {
		// Ziel erst beim Start wirklich ansprechen.
		target, err := e.ready(t.ctx, target)
		if err != nil {
			return err
		}
		// Projekte nacheinander wiederherstellen.
		for n, i := range req.Items {
			t.info("Projekt %d von %d: %s", "Project %d of %d: %s", n+1, len(req.Items), projectName(i.Project))
			item := model.RunItem{Name: projectName(i.Project), Target: target.Name, Status: model.StatusSuccess, SnapshotID: i.Snapshot}
			err := t.restoreProject(target, req.single(i))
			// Ein Abbruch beendet alles, ein Fehler nur dieses Projekt.
			if t.ctx.Err() != nil {
				return t.ctx.Err()
			}
			if err != nil {
				t.fail("%s: %v", "%s: %v", item.Name, err)
				item.Status, item.Message = model.StatusFailed, err.Error()
			}
			t.item(item)
		}
		return nil
	})
}

// --- StackArches eigene Einstellungen ---

// exported ist der Inhalt der gesicherten Einstellungsdatei.
type exported struct {
	Version  int            `json:"version"`  // Formatnummer
	At       time.Time      `json:"at"`       // Zeitpunkt
	Settings model.Settings `json:"settings"` // allgemeine Einstellungen
	Targets  []model.Target `json:"targets"`  // Ziele mit Zugangsdaten
	Jobs     []model.Job    `json:"jobs"`     // Aufgaben
}

const (
	configTag  = "stackarche-config"                  // Merkmal dieser Snapshots
	configFile = "/stackarche-settings/settings.json" // Ort der Datei darin
)

// saveConfig legt Aufgaben, Ziele und Einstellungen im verschlüsselten Backup ab.
func (t *task) saveConfig(target model.Target) error {
	e := t.e
	x := exported{Version: 1, At: time.Now()}
	var err error
	// Alles aus der Datenbank zusammentragen.
	if x.Settings, err = e.S.GetSettings(); err != nil {
		return err
	}
	if x.Targets, err = store.List[model.Target](e.S, store.Targets); err != nil {
		return err
	}
	if x.Jobs, err = store.List[model.Job](e.S, store.Jobs); err != nil {
		return err
	}
	// Als JSON in den Hilfscontainer legen und mit restic sichern.
	raw, err := json.Marshal(x)
	if err != nil {
		return err
	}
	h := helper{Prepare: func(ctx context.Context, id string) error {
		return e.D.PutArchive(ctx, id, "/", tarFiles(map[string]file{configFile: {data: raw, mode: 0o600}}))
	}}
	if err := e.onTarget(t.ctx, target, h, "backup", configFile, "--tag", configTag, "--host", e.info.Name); err != nil {
		return err
	}
	// Nur die letzten 10 Stände behalten.
	_, err = e.output(t.ctx, target, "forget", "--tag", configTag, "--group-by", "", "--keep-last", "10")
	return err
}

// ImportConfig holt Aufgaben, Ziele und Einstellungen von einem Ziel zurück. Was es hier schon gibt, bleibt
// unverändert.
func (e *Engine) ImportConfig(ctx context.Context, target model.Target) (jobs, targets int, err error) {
	// Neuesten Stand lesen.
	raw, err := e.output(ctx, target, "dump", "--no-lock", "--tag", configTag, "latest", configFile)
	if err != nil {
		return 0, 0, err
	}
	var x exported
	if err := json.Unmarshal(raw, &x); err != nil {
		return 0, 0, err
	}
	// Ein unbekanntes neueres Format lieber ablehnen.
	if x.Version > 1 {
		return 0, 0, errors.New("made by a newer version of StackArche")
	}
	// Fehlende Ziele ergänzen und zählen.
	var t model.Target
	for _, v := range x.Targets {
		if ok, err := e.S.Get(store.Targets, v.ID, &t); err != nil {
			return jobs, targets, err
		} else if ok {
			continue
		}
		if err := e.S.Put(store.Targets, v.ID, v); err != nil {
			return jobs, targets, err
		}
		targets++
	}
	// Dasselbe für Aufgaben.
	var j model.Job
	for _, v := range x.Jobs {
		if ok, err := e.S.Get(store.Jobs, v.ID, &j); err != nil {
			return jobs, targets, err
		} else if ok {
			continue
		}
		if err := e.S.Put(store.Jobs, v.ID, v); err != nil {
			return jobs, targets, err
		}
		jobs++
	}
	// Allgemeine Einstellungen übernehmen, Sprache umstellen und Zeitpläne neu laden.
	if err := e.S.Put(store.Settings, "global", x.Settings); err != nil {
		return jobs, targets, err
	}
	e.SetLanguage(x.Settings.Language)
	return jobs, targets, e.Reschedule()
}
