#!/usr/bin/env python3
"""Genera CHANGELOG.md en la raiz del workspace desde panel/web/changelog.json."""
import json
from pathlib import Path

SRC = Path(__file__).resolve().parents[1] / "panel/web/changelog.json"
DST = Path("/mnt/j/Google Antigravity/JecoNAS OS/CHANGELOG.md")

TYPE_LABELS = {
    "major": "MAJOR (X.0.0 — Cambio mayor)",
    "minor": "MINOR (x.Y.0 — Nuevas funciones)",
    "patch": "PATCH (x.y.Z — Correcciones / Seguridad)",
}

def fmt_plats(plats):
    m = {"rn104": "RN104 (armhf)", "amd64": "PC x86-64 (amd64)"}
    return ", ".join(m.get(p, p) for p in (plats or ["rn104"]))

def main():
    data = json.loads(SRC.read_text(encoding="utf-8"))
    pol = data["semverPolicy"]
    rels = data["releases"]

    lines = [
        "# Changelog de JecoNAS (RN104 + x86-64)",
        "",
        f"Política de versionado oficial: **{pol['scheme']}**",
        f"- **MAJOR (`X.0.0`):** {pol['major']}",
        f"- **MINOR (`x.Y.0`):** {pol['minor']}",
        f"- **PATCH (`x.y.Z`):** {pol['patch']}",
        "- **Plataformas:** Misma versión SemVer limpia (`X.Y.Z`, con metadato SemVer 2.0 `+armhf` / `+amd64` en formato texto único) diferenciando plataforma en etiquetas (`RN104` / `x86-64`) y nombre del artefacto (`-arm.img`, `-amd64.iso`, `-amd64.jup`).",
        "",
        f"> **Nota de alineación SemVer:** {data['migrationNote']}",
        "",
        "## Resumen de versiones",
        "",
        "| Versión | Tipo SemVer | Plataformas | Fecha | Título |",
        "| :--- | :--- | :--- | :--- | :--- |",
    ]
    for r in rels:
        t = r["type"].upper()
        plats = fmt_plats(r.get("platforms"))
        lines.append(f"| **{r['version']}** | `{t}` | {plats} | {r['date']} | {r['title']} |")

    lines.append("")
    for r in rels:
        eq_note = f" · *(antes `{r['legacyVersion']}`, cabecera .img `{r.get('firmwareHeader','')}`)*" if r.get("legacyVersion") and r["legacyVersion"] != r["version"] else ""
        t_lbl = TYPE_LABELS.get(r["type"], r["type"].upper())
        plats = fmt_plats(r.get("platforms"))
        lines.append(f"## v{r['version']} — {r['title']} ({r['date']})")
        lines.append(f"- **Tipo:** {t_lbl} · **Plataformas:** {plats}{eq_note}")
        for c in r["changes"]:
            lines.append(f"- {c}")
        lines.append("")

    DST.write_text("\n".join(lines).rstrip() + "\n", encoding="utf-8")
    print(f"Generado {DST} ({len(rels)} versiones)")

if __name__ == "__main__":
    main()
