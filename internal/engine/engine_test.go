// Tests für den Kern. Sie brauchen kein Docker und prüfen vor allem Regeln, deren Bruch Daten kosten könnte.
// Start: go test ./internal/engine
package engine

// testing ist Gos eingebautes Testwerkzeug.
import (
	"archive/tar"   // tar-Archive
	"encoding/json" // JSON lesen und schreiben
	"errors"        // Fehler erkennen und verbinden
	"io"            // Datenströme
	"reflect"       // beliebige Werte vergleichen
	"slices"        // Hilfen für Listen
	"strings"       // Texte durchsuchen und zerlegen
	"testing"       // Testwerkzeug von Go

	"github.com/Seven64/stackarche/internal/docker" // Zugang zu Docker
	"github.com/Seven64/stackarche/internal/model"  // gemeinsame Datentypen
)

// raw macht aus einem Wert JSON und bricht den Test ab, falls das nicht geht.
func raw(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// obj ist eine Kurzform für JSON-Objekte.
type obj = map[string]any

// StackArche und seine Hilfscontainer dürfen nie in der Projektliste stehen, sonst könnte es sich selbst
// anhalten.
func TestSelfIsNeverStopped(t *testing.T) {
	// Drei Container: StackArche selbst, ein Hilfscontainer und eine normale Anwendung.
	list := []docker.ContainerSummary{
		{ID: "self", Names: []string{"/stackarche"}, Labels: map[string]string{labelProject: "tools"}},
		{ID: "h", Names: []string{"/helper"}, Labels: map[string]string{helperLabel: "helper"}},
		{ID: "a", Names: []string{"/tools-app-1"}, Labels: map[string]string{labelProject: "tools"}},
	}
	// Übrig bleiben darf nur die Anwendung.
	got := group(list, "self")
	if len(got) != 1 || len(got[0].Containers) != 1 || got[0].Containers[0].ID != "a" {
		t.Fatalf("StackArche and its helpers must not appear: %+v", got)
	}
}

// Benutzen zwei Container dasselbe Volume, darf es nur einmal auftauchen.
func TestGroupMergesSharedMounts(t *testing.T) {
	// Gemeinsames Volume, ein Docker-Socket (System) und tmpfs (nicht sicherbar).
	vol := docker.MountPoint{Type: "volume", Name: "blog_db", Destination: "/x"}
	list := []docker.ContainerSummary{
		{ID: "1", Names: []string{"/blog-a-1"}, Labels: map[string]string{labelProject: "blog"}, Mounts: []docker.MountPoint{vol, {Type: "bind", Source: "/var/run/docker.sock"}}},
		{ID: "2", Names: []string{"/blog-b-1"}, Labels: map[string]string{labelProject: "blog"}, Mounts: []docker.MountPoint{vol, {Type: "tmpfs"}}},
		{ID: "3", Names: []string{"/x/alias", "/pihole"}, Image: "pihole/pihole"},
	}
	// Erwartet: ein Compose-Projekt und ein einzelner Container.
	got := group(list, "")
	if len(got) != 2 || got[0].ID != "compose:blog" || got[1].ID != "container:pihole" {
		t.Fatalf("got %+v", got)
	}
	var keys []string
	// Nur der Socket gilt als Systempfad.
	for _, m := range got[0].Mounts {
		if m.System != strings.HasSuffix(m.Source, ".sock") {
			t.Errorf("%s: system=%v", m.Source, m.System)
		}
		keys = append(keys, m.Key)
	}
	if len(keys) != 2 || !slices.Contains(keys, "vol-blog_db") {
		t.Fatalf("got mounts %v", keys)
	}
}

// Systempfade werden erkannt, ähnlich klingende Projektpfade nicht.
func TestSystemPaths(t *testing.T) {
	for p, want := range map[string]bool{
		"/": true, "/share": true, "/etc/localtime": true, "/var/run/docker.sock": true, "/dev/dri": true, "/proc": true,
		"/share/Container/app": false, "/share/CACHEDEV1_DATA": false, "/development": false, "/etc/app": false,
	} {
		if systemPath(p) != want {
			t.Errorf("%s: want %v", p, want)
		}
	}
}

// Startreihenfolge: Abhängigkeiten immer zuerst.
func TestStartOrder(t *testing.T) {
	// mk baut einen Container mit Dienstname, Abhängigkeiten und Netzwerkart.
	mk := func(id, service, depends, netmode string) *docker.Container {
		return &docker.Container{ID: id, Name: id,
			Config:     raw(t, obj{"Labels": obj{labelService: service, labelDepends: depends}}),
			HostConfig: raw(t, obj{"NetworkMode": netmode})}
	}
	// web braucht api, api braucht db und cache, side teilt sich das Netzwerk mit api.
	list := []*docker.Container{
		mk("a-web", "web", "api:service_started:false", ""), mk("b-api", "api", "db:service_healthy:true,cache:service_started:false", ""),
		mk("c-side", "side", "", "container:b-api"), mk("y-cache", "cache", "", ""), mk("z-db", "db", "", ""),
	}
	pos := map[string]int{}
	for i, c := range startOrder(list) {
		pos[c.ID] = i
	}
	// Paare prüfen: Der erste muss vor dem zweiten starten.
	for _, p := range [][2]string{{"z-db", "b-api"}, {"y-cache", "b-api"}, {"b-api", "a-web"}, {"b-api", "c-side"}} {
		if pos[p[0]] > pos[p[1]] {
			t.Errorf("%s must start before %s", p[0], p[1])
		}
	}
	// Abhängigkeiten im Kreis dürfen keinen Container verschlucken.
	loop := []*docker.Container{mk("a", "a", "b:x:x", ""), mk("b", "b", "a:x:x", "")}
	if len(startOrder(loop)) != 2 {
		t.Error("a dependency loop must not lose containers")
	}
}

// Datenbanken werden am Image erkannt, Begleitprogramme nicht.
func TestDatabaseOf(t *testing.T) {
	for image, want := range map[string]string{
		"mariadb:11": "mysql", "lscr.io/linuxserver/mariadb:latest": "mysql", "mysql@sha256:abc": "mysql",
		"postgres:16-alpine": "postgres", "ghcr.io/immich-app/postgres:14-vectorchord": "postgres", "pgvector/pgvector:pg17": "postgres",
		"nginx": "", "phpmyadmin": "", "prometheuscommunity/postgres-exporter:v0.15": "", "prodrigestivill/postgres-backup-local": "",
	} {
		if got := databaseOf(image); got != want {
			t.Errorf("%s: got %q, want %q", image, got, want)
		}
	}
}

// Ein Backup-Ziel innerhalb gesicherter Daten wird ausgeschlossen.
func TestRepoExcludes(t *testing.T) {
	// Ähnlicher Pfad als Falle: CACHEDEV1_DATA2 beginnt genauso, ist aber ein anderer Ordner.
	data := []model.Data{
		{Key: "dir-a", Type: "bind", Source: "/share/CACHEDEV1_DATA"},
		{Key: "dir-b", Type: "bind", Source: "/share/CACHEDEV1_DATA2"},
	}
	targets := []model.Target{{Type: "local", Path: "/share/CACHEDEV1_DATA/Back*up/sa"}, {Type: "smb", Path: "x"}}
	got := repoExcludes(data, targets)
	// Der Stern im Pfad muss entschärft sein.
	want := []string{"--exclude-if-present", ".stackarche-target", "--exclude", `/backup/data/dir-a/content/Back\*up/sa`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}

// Zugangsdaten für SMB, WebDAV und SFTP werden richtig zusammengestellt.
func TestRepoAccess(t *testing.T) {
	// rclone durch einen festen Wert ersetzen und am Ende zurückstellen.
	old := obscure
	obscure = func(string) (string, error) { return "OBSCURED", nil }
	t.Cleanup(func() { obscure = old })
	// Je Fall: Ziel, erwartete Adresse, erwartete Zeilen der Konfiguration.
	for _, c := range []struct {
		t    model.Target
		repo string
		conf []string
	}{
		{model.Target{Type: "smb", Host: "10.0.0.2", Share: "Backup", Path: "/nas/sa/", User: "u", Password: "geheim"}, "rclone:saa:Backup/nas/sa", []string{"type = smb", "host = 10.0.0.2", "user = u", "pass = OBSCURED"}},
		{model.Target{Type: "webdav", URL: "https://dav.example/x", Path: "sa", User: "u", Password: "geheim"}, "rclone:saa:sa", []string{"type = webdav", "url = https://dav.example/x", "vendor = other"}},
		{model.Target{Type: "sftp", Host: "h", Port: 2222, Path: "/share/Backup/sa", User: "u", PrivateKey: "KEY\r\n", HostKey: "h ssh-ed25519 AAAA"}, "rclone:saa:/share/Backup/sa", []string{"port = 2222", "key_file = /run/stackarche/key-a", "known_hosts_file = /run/stackarche/known_hosts-a"}},
	} {
		c.t.RepoPassword = "repo-geheim"
		a, err := repoAccess(c.t, "a")
		if err != nil {
			t.Fatal(err)
		}
		// Adresse und Zeilen vergleichen.
		if a.repo != c.repo {
			t.Errorf("repo %q, want %q", a.repo, c.repo)
		}
		for _, l := range c.conf {
			if !strings.Contains(a.rclone, l+"\n") {
				t.Errorf("%s: %q is missing in\n%s", c.t.Type, l, a.rclone)
			}
		}
		// Das Passwort darf nirgends im Klartext auftauchen.
		if strings.Contains(a.rclone+a.repo, "geheim") {
			t.Errorf("%s: plain password leaked", c.t.Type)
		}
	}
	// Eingeschmuggelte Zeilenumbrüche und unbekannte SFTP-Server werden abgelehnt.
	if _, err := repoAccess(model.Target{Type: "smb", Host: "x\ntype = local"}, "a"); err == nil {
		t.Error("line breaks must be refused")
	}
	if _, err := repoAccess(model.Target{Type: "sftp", Host: "h"}, "a"); err == nil {
		t.Error("an SFTP server without a pinned key must be refused")
	}
	// Bei Festplatten steht immer die Prüfung der Kennung davor.
	a, _ := repoAccess(model.Target{ID: "id1", Type: "usb", Path: "/share/external/D/sa"}, "a")
	if len(a.guard) == 0 || a.guard[len(a.guard)-1] != "id1" || a.mounts[0].Type != "bind" {
		t.Errorf("a disk must always be guarded: %+v", a)
	}
}

// Der obere Teil eines Pfads wird richtig bestimmt, bei USB drei Ebenen tief.
func TestMissingVolumeRoot(t *testing.T) {
	for p, want := range map[string]string{
		"/share/CACHEDEV1_DATA/Container/app": "/share/CACHEDEV1_DATA", "/share/Container": "/share", "/share/Container/app": "/share/Container",
		"/opt": "/opt", "/share/external/DEV3301_1/sa": "/share/external/DEV3301_1", "/share/external/DEV3301_1": "/share/external/DEV3301_1",
	} {
		if got := rootOf(p); got != want {
			t.Errorf("%s: got %s, want %s", p, got, want)
		}
	}
}

// Aus der Fehlerausgabe von restic wird die nützlichste Zeile ausgewählt.
func TestLastMessage(t *testing.T) {
	for in, want := range map[string]string{
		"Load(<x>) failed\nFatal: wrong password or no key found\n":                          "wrong password or no key found",
		`{"message_type":"exit_error","code":12,"message":"Fatal: wrong password"}`:          "wrong password",
		`{"message_type":"error","error":{"message":"open /x: permission denied"},"item":1}`: "open /x: permission denied",
		"": "",
	} {
		if got := lastMessage(in); got != want {
			t.Errorf("%q: got %q", in, got)
		}
	}
}

// Die Snapshot-Liste von restic wird richtig gelesen und sortiert.
func TestParseSnapshots(t *testing.T) {
	// cc hat kein Projekt und muss wegfallen, bb ist ein Sicherheits-Snapshot.
	in := `[{"id":"aa","time":"2026-01-01T00:00:00Z","tags":["stackarche","project=compose:a","run=r1","job=j"]},
	{"id":"bb","time":"2026-02-01T00:00:00Z","tags":["stackarche","project=compose:a","safety"],"summary":{"total_bytes_processed":5}},
	{"id":"dd","time":"2025-02-01T00:00:00Z","tags":["stackarche","project=container:b"]},
	{"id":"cc","time":"2026-03-01T00:00:00Z","tags":["stackarche"]}]`
	got, err := parseSnapshots([]byte(in))
	if err != nil || len(got) != 3 || got[0].ID != "bb" || !got[0].Safety || got[1].JobID != "j" {
		t.Fatalf("got %+v, %v", got, err)
	}
	// Als neuester Stand darf nie ein Sicherheits-Snapshot angeboten werden.
	latest := LatestPerProject(got)
	if len(latest) != 2 || latest[0].ID != "aa" || latest[1].ID != "dd" {
		t.Fatalf("safety snapshots must not be offered as latest: %+v", latest)
	}
}

// Beispielname eines Volumes ohne eigenen Namen.
const anon = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// manifest liefert ein Beispielprojekt mit allen kniffligen Fällen: unbekannte Einstellung, sehr große Zahl,
// Volumes ohne Namen, feste Adresse, zweites Netzwerk.
func manifest(t *testing.T) model.Manifest {
	return model.Manifest{
		// Ein laufendes Compose-Projekt.
		ProjectID: "compose:blog", Project: "blog", Compose: true,
		Containers: []model.Container{{
			ID: "abcdef123456ffff", Name: "blog-web-1", Image: "nginx:1", SavedImage: "stackarche/blog-web-1:r1", Running: true,
			// „Unknown“ ist absichtlich eine Einstellung, die StackArche nicht kennt.
			Config: raw(t, obj{"Hostname": "abcdef123456", "Image": "nginx:1", "Env": []string{"A=1"}, "Unknown": 7,
				"Labels": obj{labelProject: "blog", labelDir: "/share/Container/blog", labelFiles: "/share/Container/blog/docker-compose.yml"}}),
			// Die Speichergröße ist eine Zahl, die beim Umrechnen ungenau würde.
			HostConfig: json.RawMessage(`{"NetworkMode":"blog_default","Memory":9007199254740993,
				"Binds":["blog_data:/data:rw","/share/Container/blog/conf:/conf:ro","/etc/localtime:/etc/localtime:ro"],
				"Mounts":[{"Type":"bind","Source":"/share/Media","Target":"/media"},{"Type":"volume","Target":"/anon2"}],
				"PortBindings":{"80/tcp":[{"HostIp":"","HostPort":"8080"}]},"Links":["/blog-web-1:me"]}`),
			// Zwei Netzwerke, das erste mit fester Adresse.
			Networks: map[string]json.RawMessage{
				"blog_default": raw(t, obj{"Aliases": []string{"web", "abcdef123456", "blog-web-1"}, "IPAMConfig": obj{"IPv4Address": "172.30.0.9"}, "IPAddress": "172.30.0.9"}),
				"proxy":        raw(t, obj{"Aliases": nil}),
			},
			// Drei Volumes, zwei davon ohne eigenen Namen.
			Mounts: []docker.MountPoint{
				{Type: "volume", Name: "blog_data", Destination: "/data", RW: true}, {Type: "volume", Name: anon, Destination: "/anon", RW: true},
				{Type: "volume", Name: strings.Repeat("f", 64), Destination: "/anon2", RW: true},
			},
		}},
		// Netzwerke, Volumes und die gesicherten Daten.
		Networks: []docker.Network{
			{Name: "blog_default", Labels: map[string]string{labelProject: "blog"}, IPAM: raw(t, obj{"Config": []obj{{"Subnet": "172.30.0.0/16"}}})},
			{Name: "proxy"},
		},
		Volumes: []docker.Volume{{Name: "blog_data", Labels: map[string]string{labelProject: "blog"}}, {Name: anon}, {Name: strings.Repeat("f", 64)}},
		Data: []model.Data{
			{Key: "vol-blog_data", Type: "volume", Source: "blog_data"}, {Key: "dir-conf", Type: "bind", Source: "/share/Container/blog/conf"},
			{Key: "dir-media", Type: "bind", Source: "/share/Media"},
		},
		Files: []model.Files{{Dir: "/share/Container/blog"}},
	}
}

// hostOf holt die Host-Einstellungen aus der fertigen Anfrage.
func hostOf(c planContainer) map[string]any { return c.body["HostConfig"].(map[string]any) }

// Wiederherstellung am alten Ort: Alles bleibt, wie es war.
func TestPlanAtOriginalPlace(t *testing.T) {
	p, err := makePlan(manifest(t), RestoreRequest{Images: true})
	if err != nil {
		t.Fatal(err)
	}
	c := p.containers[0]
	h := hostOf(c)
	if p.project != "compose:blog" || c.Name != "blog-web-1" || c.body["Image"] != "stackarche/blog-web-1:r1" {
		t.Errorf("got %s %s %v", p.project, c.Name, c.body["Image"])
	}
	// Der von Docker vergebene Rechnername wird nicht festgeschrieben.
	if _, ok := c.body["Hostname"]; ok {
		t.Error("the generated hostname must not be pinned")
	}
	// Unbekannte Einstellungen und große Zahlen bleiben genau erhalten.
	if c.body["Unknown"] == nil {
		t.Error("unknown settings must survive")
	}
	if h["Memory"].(json.Number).String() != "9007199254740993" {
		t.Errorf("large number changed: %v", h["Memory"])
	}
	// Eingebundene Ordner unverändert, dazu das Volume ohne Namen.
	want := []string{"blog_data:/data:rw", "/share/Container/blog/conf:/conf:ro", "/etc/localtime:/etc/localtime:ro", anon + ":/anon"}
	if !reflect.DeepEqual(h["Binds"], want) {
		t.Errorf("binds %v", h["Binds"])
	}
	if h["Mounts"].([]any)[1].(map[string]any)["Source"] != strings.Repeat("f", 64) {
		t.Errorf("unnamed volume lost: %v", h["Mounts"])
	}
	// Im Netzwerk: Zweitnamen ohne alte ID, feste Adresse bleibt, momentane Adresse fällt weg.
	ep := c.body["NetworkingConfig"].(map[string]any)["EndpointsConfig"].(map[string]any)["blog_default"].(map[string]any)
	if !reflect.DeepEqual(ep["Aliases"], []string{"web", "blog-web-1"}) || ep["IPAMConfig"] == nil || ep["IPAddress"] != nil {
		t.Errorf("endpoint %v", ep)
	}
	// Das zweite Netzwerk wird nachträglich verbunden.
	if len(c.extra) != 1 || c.extra["proxy"] == nil {
		t.Errorf("second network missing: %v", c.extra)
	}
}

// Wiederherstellung unter neuem Namen: Nichts darf das Original berühren.
func TestPlanUnderNewNameTouchesNothingOld(t *testing.T) {
	p, err := makePlan(manifest(t), RestoreRequest{NewName: "test", PathMap: []PathMapping{{"/share/Media", "/share/Kopie"}}})
	if err != nil {
		t.Fatal(err)
	}
	c := p.containers[0]
	h := hostOf(c)
	if p.project != "compose:test" || c.Name != "test-web-1" || c.body["Image"] != "nginx:1" {
		t.Errorf("got %s %s %v", p.project, c.Name, c.body["Image"])
	}
	// Volumes und Ordner haben neue Namen, Systempfade nicht.
	want := []string{"test_data:/data:rw", "/share/Container/blog-test/conf:/conf:ro", "/etc/localtime:/etc/localtime:ro", "test_0123456789ab:/anon"}
	if !reflect.DeepEqual(h["Binds"], want) {
		t.Errorf("binds %v", h["Binds"])
	}
	if h["Mounts"].([]any)[0].(map[string]any)["Source"] != "/share/Kopie" {
		t.Errorf("mounts %v", h["Mounts"])
	}
	// Der Port muss leer sein, damit Docker einen freien wählt.
	if got := h["PortBindings"].(map[string]any)["80/tcp"].([]any)[0].(map[string]any)["HostPort"]; got != "" {
		t.Errorf("port %v would collide with the original", got)
	}
	// Compose soll das neue Projekt erkennen.
	labels := c.body["Labels"].(map[string]any)
	if labels[labelProject] != "test" || labels[labelFiles] != "/share/Container/blog-test/docker-compose.yml" {
		t.Errorf("labels %v", labels)
	}
	// Eigenes Netzwerk wird umbenannt und verliert den Adressbereich, fremdes bleibt.
	if h["NetworkMode"] != "test_default" || p.networks[0].Name != "test_default" || p.networks[0].IPAM != nil || p.networks[1].Name != "proxy" {
		t.Errorf("networks %v %+v", h["NetworkMode"], p.networks)
	}
	ep := c.body["NetworkingConfig"].(map[string]any)["EndpointsConfig"].(map[string]any)["test_default"].(map[string]any)
	if ep["IPAMConfig"] != nil {
		t.Error("the fixed address belongs to the original")
	}
	if !reflect.DeepEqual(h["Links"], []string{"test-web-1:me"}) {
		t.Errorf("links %v", h["Links"])
	}
	// Kein Ziel darf gleich der Quelle sein.
	for _, d := range p.data {
		if d.Dest == d.Source {
			t.Errorf("%s would overwrite the original", d.Dest)
		}
	}
	if p.files[0].Dest != "/share/Container/blog-test" || p.volumes[0].Labels[labelProject] != "test" {
		t.Errorf("files %+v volumes %+v", p.files, p.volumes)
	}
}

// Umgeleitete Ordner: Die genauere Regel gewinnt, ähnliche Namen bleiben unberührt.
func TestPathMapping(t *testing.T) {
	p := newPlanner(model.Manifest{}, RestoreRequest{PathMap: []PathMapping{{"/share/CACHEDEV1_DATA", "/share/CACHEDEV2_DATA"}, {"/share/CACHEDEV1_DATA/a", "/share/x"}}})
	for in, want := range map[string]string{
		"/share/CACHEDEV1_DATA/b/c": "/share/CACHEDEV2_DATA/b/c", "/share/CACHEDEV1_DATA/a/z": "/share/x/z",
		"/share/CACHEDEV1_DATA2/b": "/share/CACHEDEV1_DATA2/b", "/etc/localtime": "/etc/localtime",
	} {
		if got := p.path(in); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
}

// Ordner, die Container brauchen, aber nicht im Backup sind, werden gemeldet.
func TestMissingFoldersAreReported(t *testing.T) {
	p, err := makePlan(manifest(t), RestoreRequest{Data: true, DataKeys: []string{"vol-blog_data", "dir-conf"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := p.missingFolders(RestoreRequest{Data: true}); !reflect.DeepEqual(got, []string{"/share/Media"}) {
		t.Fatalf("got %v", got)
	}
}

// Ordner berühren sich, wenn einer im anderen liegt, aber nicht bei bloß ähnlichem Namen.
func TestTouches(t *testing.T) {
	d := planData{Data: model.Data{Type: "bind"}, Dest: "/share/a/b"}
	for src, want := range map[string]bool{"/share/a": true, "/share/a/b": true, "/share/a/b/c": true, "/share/a/bc": false, "/share/x": false, "/": false} {
		if got := d.touches(docker.MountPoint{Type: "bind", Source: src}); got != want {
			t.Errorf("%s: got %v", src, got)
		}
	}
}

// Beim Laden der Images verschwindet der vorangestellte Ordnername, der Inhalt bleibt gleich.
func TestRenameTarForImageLoad(t *testing.T) {
	// Kleines Archiv mit dem Ordner images/ davor.
	src := tarFiles(map[string]file{"/images/manifest.json": {data: []byte("[]"), mode: 0o644}, "/images/blobs/sha256/x": {data: []byte("layer"), mode: 0o600}})
	r := tar.NewReader(renameTar(src, func(n string) string { return strings.TrimPrefix(strings.TrimPrefix(n, "images"), "/") }))
	got := map[string]string{}
	// Umbenanntes Archiv lesen und den Inhalt merken.
	for {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r)
		got[h.Name] = string(b)
	}
	if got["manifest.json"] != "[]" || got["blobs/sha256/x"] != "layer" {
		t.Fatalf("got %v", got)
	}
}
