"""The Zoomies Cloud price on zoomies.sh, read from the Cloud site once per build.

The docs say "a flat monthly subscription" and send the reader to the Cloud site
for the number, because the number is the Cloud site's to change. Typing it into
a docs page would be a second copy that drifts the day the price moves, with
nothing to say so. So it is read from the page that owns it, when the site is
built, and the pages that show it take it from ``extra.cloud_price``.

Showing no price is only less persuasive; showing the wrong one is wrong. So
the figure is left out, and the pages fall back to "See Cloud pricing", when the
page cannot be read, names no price, or names two different ones. A build that
cannot reach the Cloud site still builds: a developer running ``mkdocs serve``
offline should not be stopped by it.
"""

from __future__ import annotations

import html
import logging
import re
import urllib.request

log = logging.getLogger("mkdocs.hooks.cloud")

PRICING_URL = "https://cloud.zoomies.sh/pricing"

# The Cloud site's own sentence is "£4.95 a month per controller" (and "£4.95 /
# month per controller" elsewhere). Matching the whole phrase keeps a different
# charge, say a per-seat one, from being read as this one.
_price = re.compile(r"£\s?(\d{1,4}(?:\.\d{2})?)\s*(?:/|a)\s*month per controller", re.I)
_markup = re.compile(r"<(script|style)\b.*?</\1>|<[^>]+>", re.S | re.I)


def price(page: str) -> str | None:
    """The one monthly price the page states, such as ``£4.95``, or None."""
    text = html.unescape(re.sub(r"\s+", " ", _markup.sub(" ", page)))
    found = {m.group(1) for m in _price.finditer(text)}
    return f"£{found.pop()}" if len(found) == 1 else None


def _get(url: str) -> str | None:
    request = urllib.request.Request(url, headers={"User-Agent": "zoomies.sh docs build"})
    try:
        with urllib.request.urlopen(request, timeout=10) as resp:
            return resp.read(1_000_000).decode("utf-8", errors="replace")
    except (OSError, ValueError) as err:
        # Info, not a warning: --strict turns a warning into a failed build, and
        # an offline build is allowed to succeed.
        log.info("%s: %s; the Cloud pages will say 'See Cloud pricing' instead of a figure", url, err)
        return None


def on_config(config):
    page = _get(PRICING_URL)
    config["extra"]["cloud_price"] = price(page) if page else None
    return config
