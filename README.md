# Reirista

A self-hostable image host and gallery whose frontend recreates the layout and workflow of Canon's former irista service. Not affiliated with Canon.

Licensed under AGPL-3.0.

Status: concept stage. See [docs/CONCEPT.md](docs/CONCEPT.md).

## Frontend draft

A static draft of every screen, built from mock data (abstract placeholder photos):

```sh
python3 tools/build_draft.py                 # writes dist/draft (needs ImageMagick for the mock photos)
python3 -m http.server 8765 --directory dist/draft
```

Then open http://localhost:8765/draft.html. Layout and compatibility rules are in
[docs/UI-SPEC.md](docs/UI-SPEC.md); tests are in [tools/test](tools/test/README.md).

Fonts: Montserrat, SIL Open Font License ([web/static/fonts/OFL.txt](web/static/fonts/OFL.txt)).
