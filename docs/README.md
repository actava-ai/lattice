# The site at lattice.actava.ai

This folder is the Astro project behind lattice.actava.ai: the home page (`src/pages/index.astro`) and the
docs under `/docs/` (Starlight, pages in `src/content/docs/docs/`). The Go build never reads it.

## Work on it

```sh
cd docs
npm install
npm run dev        # http://localhost:4321, reloads on save
npm run build      # the static site in dist/, as CI and the deploy build it
```

The sidebar is in `astro.config.mjs`; images and logos are in `img/`, served from the site's root.

## How it is published

CI builds the site on every change, so a broken page fails the build. Nothing deploys it: the repo has
no Pages workflow. To serve it, add one that uploads `docs/dist/` to GitHub Pages, turn on Pages for
`actava-ai/lattice` (Settings > Pages > Source: GitHub Actions) and point a `lattice` CNAME at
`actava-ai.github.io` in actava.ai's DNS.
