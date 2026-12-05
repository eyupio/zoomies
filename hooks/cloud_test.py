"""How hooks/cloud.py reads the Cloud price.

The figure on the docs pages is whatever the Cloud site states, so the reader
must take exactly one monthly per-controller price and refuse everything else:
a wrong price on a marketing page is worse than none.

Run with: python3 hooks/cloud_test.py (internal/docs runs it with the Go tests).
"""

from __future__ import annotations

import os
import sys
import unittest
import unittest.mock
import urllib.error

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import cloud  # noqa: E402


class PriceTests(unittest.TestCase):
    def test_reads_the_pricing_sentence(self):
        page = "<main><p>£4.95 a month per controller. Unlimited runners.</p></main>"
        self.assertEqual(cloud.price(page), "£4.95")

    def test_reads_the_slash_form_split_across_tags(self):
        page = "<b>£4.95</b>\n<span>/ month per controller.</span>"
        self.assertEqual(cloud.price(page), "£4.95")

    def test_the_same_price_stated_twice_is_one_price(self):
        page = "<p>£4.95 a month per controller</p><p>£4.95 / month per controller</p>"
        self.assertEqual(cloud.price(page), "£4.95")

    def test_two_different_prices_are_left_out(self):
        page = "<p>£4.95 a month per controller</p><p>£9 a month per controller</p>"
        self.assertIsNone(cloud.price(page))

    def test_a_charge_that_is_not_per_controller_is_left_out(self):
        self.assertIsNone(cloud.price("<p>£4.95 a month per seat</p>"))

    def test_a_price_in_a_script_is_ignored(self):
        self.assertIsNone(cloud.price("<script>var p='£4.95 a month per controller'</script>"))

    def test_no_price_is_none(self):
        self.assertIsNone(cloud.price("<p>Pricing is coming soon.</p>"))


class BuildTests(unittest.TestCase):
    def test_an_unreachable_cloud_site_leaves_the_figure_out(self):
        with unittest.mock.patch("urllib.request.urlopen", side_effect=urllib.error.URLError("offline")):
            config = cloud.on_config({"extra": {}})
        self.assertIsNone(config["extra"]["cloud_price"])


if __name__ == "__main__":
    unittest.main()
