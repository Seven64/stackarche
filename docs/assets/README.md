# Bilder für GitHub

Schwarz-Weiß-Set aus `#0A0A0A` und `#FFFFFF`. Das Zeichen zeigt einen Stapel Container, geborgen im Rumpf einer Arche. Es hat dieselbe Geometrie wie
in der Oberfläche.

| Datei | Zweck |
|---|---|
| `mark-black`, `mark-white` (SVG, PNG) | Zeichen allein, transparent |
| `logo-black`, `logo-white` (SVG, PNG) | Zeichen mit Schriftzug, transparent; `black` für hellen, `white` für dunklen Grund |
| `avatar` (SVG, PNG) | Quadratisches Bild, 512 × 512, auch rund zugeschnitten lesbar |
| `banner` (SVG, PNG) | Social Preview, 1280 × 640 |
| `aufbau-*`, `ablauf-*` (SVG) | Diagramme der README für hellen und dunklen Modus, `-en` für Englisch |

Alles neu erzeugen: `python docs/assets/render.py ORDNER_MIT_OPEN_SANS`, danach `node docs/assets/render-png.mjs`. Texte und Farben stehen im Skript,
die Bilder nicht von Hand ändern.

Die Bildschirmfotos in `docs/images` macht der Oberflächentest auf GitHub mit Beispielprojekten (Artefakt `screenshots`).

## Auf GitHub hochladen

GitHub übernimmt das Vorschaubild nicht aus dem Repository: *Settings → General → Social preview → Edit → Upload an image*, dann `banner.png` wählen.
