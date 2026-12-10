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

CI builds the site on every change. `.github/workflows/docs.yml` deploys it to GitHub Pages on each push
to `main` that touches `docs/`, and only in `actava-ai/lattice`, never in a fork.

## Going live the first time

Until these three steps are done, the site does not serve and the README's links to it do not resolve.
They need an admin of `actava-ai/lattice` and access to actava.ai's DNS.

1. **Turn on Pages** for `actava-ai/lattice`, built by GitHub Actions: Settings > Pages > Build and
   deployment > Source: **GitHub Actions**. With the CLI:

   ```sh
   gh api -X POST repos/actava-ai/lattice/pages -f build_type=workflow
   ```

2. **Point the domain at it.** In actava.ai's DNS, add a CNAME record:

   | Name | Type | Value |
   |---|---|---|
   | `lattice` | CNAME | `actava-ai.github.io` |

   Then set the custom domain on the repo, Settings > Pages > Custom domain: `lattice.actava.ai`, or:

   ```sh
   gh api -X PUT repos/actava-ai/lattice/pages -f cname=lattice.actava.ai
   ```

   A Pages site deployed by Actions takes its domain from this setting; it has no `CNAME` file.
   Verifying actava.ai for the organisation (Settings > Pages > Verified domains, in the org's
   settings) keeps anyone else from claiming the subdomain.

3. **Deploy and check.** Run the workflow once, then turn on Settings > Pages > **Enforce HTTPS** when
   GitHub has issued the certificate (it can take a few minutes after the DNS record resolves):

   ```sh
   gh workflow run docs.yml --repo actava-ai/lattice
   dig +short lattice.actava.ai     # actava-ai.github.io and GitHub's addresses
   curl -sI https://lattice.actava.ai/docs/ | head -1
   ```

After that, every push to `main` that touches `docs/` redeploys the site.
