# Zoomies Cloud landing mocks: shared brief

Working material under `.impeccable/mocks/` (gitignored, never shipped). Three
options are being mocked in parallel, A, B and C, on the SAME visual system so
the owner is choosing a design idea, not a palette.

## What is being designed

The zoomies.sh docs site (MkDocs Material, heavily themed) promotes the free,
open-source self-hosted controller. It also has an OPTIONAL PAID service,
Zoomies Cloud (hosted controller), which today is buried: a 14px "Hosted option"
whisper under the home hero CTA, a two-column "Your runners. Your choice."
section near the bottom of the home page, and `/cloud/`, a plain prose article
with a default-styled diagram. Goal: promote Cloud far more, with overdrive-level
craft, WITHOUT lying and WITHOUT hiding the free path.

Two pages are mocked per option:
- the HOME page (zoomies.sh/): first viewport + one lower "second screen"
- the CLOUD page (zoomies.sh/cloud/): first viewport

## Frame spec (hard)

Each mock is ONE html file in this folder, linking `./base.css` and `./theme.js`
(do not edit them; add your own `<style>` for the option). Paste the contents of
`./header.html` verbatim at the top of the frames that need a header. Frames are
`<section class="frame" id="home-1">` etc., each EXACTLY 1440x900, `overflow:hidden`,
stacked vertically with a 40px gap in a neutral `body` so each can be
element-screenshotted. Frame ids: `home-1` (header + hero, 86px header + 814px),
`home-2` (the lower screen, no header), `cloud-1` (header + Cloud page first
viewport). Light theme is the default; `?theme=dark` must also look right (use
the tokens in base.css, never raw hex for ink/paper/line). Real product
screenshots live at `../../../docs/screenshots/*.webp` (e.g. `overview-light.webp`,
`overview-dark.webp`, `hosts-light.webp`, `jobs-light.webp`); brand marks at
`../../../docs/brand/` (`logo-black-transparent.svg`, `logo-white-transparent.svg`,
`mark-*.svg`, `paw-swish-*.png`). Swap light/dark images with the `.on-light` /
`.on-dark` classes.

## System (inherit, do not reinvent)

Paper/ink neutrals, Fraunces 600 for display headings (tight, large), IBM Plex
Sans body, Plex Mono for commands and small data, Runner Blue for interactive
accent, 5px button radius, hairline `--line` borders, flat at rest (no
shadows except a faint one on a product window), no gradients on text, no glow,
no glassmorphism, no emoji, no stock "icon in a tinted square" cards. Status
colours keep ONE meaning each: `--busy` (cyan) = a runner executing a job and
nothing else; `--idle` (green) = idle/healthy; `--runner-blue` = interactive
accent. Pair every status colour with a shape or text. Section rhythm: more space
above a heading than below.

## Verified claims you may use (and nothing else)

From docs/cloud.md and the public Cloud site. Never invent numbers, customers,
testimonials, uptime figures, logos or benchmarks.
- Zoomies Cloud is the optional paid way to run Zoomies without running the
  controller. Same open-source controller, hosted and kept current by Zoomies.
- Jobs still run on machines YOU supply: cloud VM, lab, office server, spare
  desktop, laptop. Runner compute is separate (your provider or power bill).
- Upgrades applied for you: new releases are backed up first and put back if a
  check fails.
- Backups: encrypted, checked after every one is taken. Recovery: a lost
  controller is brought back from its newest verified backup.
- Team sign-in: invite people by email with a role; passkeys and two-step
  verification included. Support: open a ticket from the Cloud portal.
- Machines connect OUTBOUND only; one command joins a machine
  (`sudo sh join.sh --controller https://<your-controller>`); optional Tailcat
  private connections reach machines behind a router.
- Pricing: a flat monthly subscription per controller, no per-runner, per-minute
  or per-job charge. The public Cloud site shows "£4.95 / month per controller".
  14-day trial: a card is taken, nothing is charged until it ends. Cancel any
  time. Show the price at most once per page and mark it in a visible footnote
  as "Price from cloud.zoomies.sh" so the owner can see it is sourced.
- The free self-hosted controller stays free (AGPL-3.0). Both paths stay visible
  and honest: never imply self-hosting is worse, only that Cloud means one
  fewer service to patch, back up and recover.
- Links (visual only): trial https://cloud.zoomies.sh/signup?start=1, pricing
  https://cloud.zoomies.sh/pricing, free path `quickstart`.
- Product screenshots are "example fleet" data; label any illustrative event feed
  "Illustrative" or "Example".

## Voice

British spelling (organisation, behaviour, utilisation). NO em dashes anywhere,
and no spaced double hyphen as a stand-in; use commas, colons, semicolons or
parentheses. Sentence case. Plain, warm, a little playful in the brand's
dog-park register (optional, always with a plain equivalent). Headlines are
short; claims are specific. Never write "revolutionary", "seamless",
"supercharge", "unlock", "effortless".

## Each option must

1. Make the offer intelligible and the action unmistakable in the first
   viewport: a primary "Start free trial" and a visible way to the free path.
2. Demonstrate something only this product can prove (see your option's brief).
3. State its signature interaction and motion in an HTML comment at the top of
   the file (what it does, the technique, the static fallback, the reduced-motion
   behaviour). A working minimal version of the signature interaction is a bonus;
   the resting state must carry the screenshot on its own.
4. Be responsive-minded (the mock is 1440 but do not use fixed pixel layouts
   that obviously could not reflow) and keep text contrast at WCAG AA.

## Process

Write the file, screenshot each frame with Playwright
(`require('playwright')`, chromium, `deviceScaleFactor: 1`, element screenshot
of `#home-1`, `#home-2`, `#cloud-1`, serve the folder over a local static server
so relative paths resolve, wait for fonts) into `./shots/<option>-<frame>.png`,
LOOK at the images, fix everything one look shows in one batch, then re-shoot
once. Do not hunt for more after that. Report: file path, the three shot paths,
three sentences on the idea, and anything you could not do. Under 150 words.
