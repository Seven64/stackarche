# Test auf der eigenen QNAP

**Stand:** 2026-12-25, Version 0.1.0. 
Dauert etwa eine halbe Stunde. Für den Test wird nur ein Wegwerf-Projekt gelöscht, deine echten Container nicht.

**Notiere dir vorab:** Modell, QTS-/QuTS-Version, Version von Container Station.

## 1. Testprojekt anlegen

In Container Station unter **Anwendungen > Erstellen** mit dem Namen `archetest`:

```yaml
services:
  web:
    image: nginx:alpine
    ports: ["18080:80"]
    volumes:
      - inhalt:/usr/share/nginx/html
volumes:
  inhalt: {}
```

- [ ] `http://IP-DER-NAS:18080` zeigt die nginx-Seite

## 2. Installation

- [ ] StackArche nach [Anleitung](INSTALLATION.md) installiert, Oberfläche erreichbar
- [ ] Unter **Projekte** erscheinen alle Container der NAS

## 3. Ziele

- [ ] USB-Festplatte angelegt (Pfad in der File Station oder per SSH unter `/share/external/` nachsehen)
- [ ] Zweites Ziel angelegt, z. B. SMB auf Fritzbox oder anderer QNAP
- [ ] Notfallblatt heruntergeladen und geöffnet

## 4. Sichern

- [ ] `archetest` auf beide Ziele gesichert, Ergebnis **Erfolgreich**
- [ ] Die nginx-Seite ist danach wieder erreichbar
- [ ] USB-Platte in QTS auswerfen, noch einmal nur auf die Platte sichern: klare Fehlermeldung
- [ ] Platte wieder anstecken, noch einmal sichern: klappt wieder

## 5. Wiederherstellen

- [ ] `archetest` **unter neuem Namen daneben** wiederhergestellt, beide laufen
- [ ] Beide Projekte in Container Station gelöscht, auch das Volume
- [ ] `archetest` an den alten Ort wiederhergestellt, Seite ist wieder da
- [ ] Erscheint das Projekt in Container Station wieder unter **Anwendungen**? (offene Frage, bitte melden)

## 6. Notfall

- [ ] StackArche **und das Volume `stackarche-data`** gelöscht
- [ ] Neu installiert, **Vorhandenes Backup verbinden**, Einstellungen übernommen
- [ ] Alle Snapshots und Aufgaben sind wieder da

Etwas klappt nicht? Bitte ein [Issue](https://github.com/Seven64/stackarche/issues) mit den Notizen von oben und dem Protokoll des Laufs anlegen. Vorher Namen und Pfade prüfen, die nicht öffentlich werden sollen.
