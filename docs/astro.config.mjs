// lattice.actava.ai: the home page (src/pages/index.astro) and the docs under /docs/.
// Images come from ./img, which the README uses too, so there is one copy.
import { defineConfig } from "astro/config";
import starlight from "@astrojs/starlight";

const newsOrigin = process.env.ACTAVA_NEWS_ORIGIN || "https://www.actava.ai";

export default defineConfig({
  site: "https://lattice.actava.ai",
  devToolbar: { enabled: false },
  publicDir: "./img",
  redirects: {
    "/docs/examples/review-before-compute": "/docs/examples/kras-protein-design/",
    "/docs/examples/challenge-05": "/docs/examples/kras-protein-design/",
    // One story covers all the studies; each study's link opens its section.
    "/blog": `${newsOrigin}/news/research-search-brings-superintelligence`,
    "/blog/perturbseq-atlas": `${newsOrigin}/news/research-search-brings-superintelligence#perturbseq-atlas`,
    "/blog/kras-pmhc": `${newsOrigin}/news/research-search-brings-superintelligence#kras`,
    "/blog/weight-space-programming": `${newsOrigin}/news/research-search-brings-superintelligence#weight-space-programming`,
  },
  integrations: [
    starlight({
      title: "Lattice",
      description: "The agent harness for scientific discovery.",
      logo: { light: "./img/lattice.svg", dark: "./img/lattice-on-ink.svg", alt: "Lattice", replacesTitle: true },
      favicon: "/lattice-mark.svg",
      social: [{ icon: "github", label: "GitHub", href: "https://github.com/actava-ai/lattice" }],
      editLink: { baseUrl: "https://github.com/actava-ai/lattice/edit/main/docs/" },
      lastUpdated: true,
      customCss: ["./src/styles/brand.css"],
      sidebar: [
        {
          label: "Get started",
          items: [
            { slug: "docs/get-started/overview" },
            { slug: "docs/get-started/install" },
            { slug: "docs/get-started/quickstart" },
            { slug: "docs/get-started/first-campaign" },
          ],
        },
        {
          label: "Concepts",
          items: [
            { slug: "docs/concepts/architecture" },
            { slug: "docs/concepts/scalability" },
            { slug: "docs/concepts/composability" },
            { slug: "docs/concepts/context" },
            { slug: "docs/concepts/cost" },
          ],
        },
        {
          label: "Guides",
          items: [
            { slug: "docs/guides/accounts" },
            { slug: "docs/guides/modal-pools" },
            { slug: "docs/guides/daytona-pools" },
            { slug: "docs/guides/e2b-pools" },
            { slug: "docs/guides/campaign-files" },
            { slug: "docs/guides/claude-and-codex" },
            { slug: "docs/guides/watching-a-run" },
            { slug: "docs/guides/the-grid" },
          ],
        },
        {
          label: "Reference",
          items: [
            { slug: "docs/reference/commands" },
            { slug: "docs/reference/campaign-file" },
            { slug: "docs/reference/files-and-paths" },
          ],
        },
        {
          label: "Help",
          items: [{ slug: "docs/help/troubleshooting" }],
        },
        {
          label: "Examples",
          items: [{ slug: "docs/examples/weight-space-programming" }, { slug: "docs/examples/one-agent-per-perturbation" },
            { slug: "docs/examples/kras-protein-design" }],
        },
      ],
    }),
  ],
});
