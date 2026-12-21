import os
from collections import Counter
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import patch

import httpx
import recovery
import scrape_address as address
import scrape_imot as imot
import scrape_sales as sales
from test_address import item, page, TIME
from test_imot import sample


class RecoveryTests(unittest.TestCase):
    def test_confirm_changed_price(self):
        calls = Counter()

        def fetch(url):
            number = int(url.split("=")[-1])
            calls[number] += 1
            rows = [dict(item(i), operation_id=1, estateTypeLabel="Двустаен апартамент")
                    for i in range(number * 20 - 19, number * 20 + 1)]
            if number == 2:
                rows[0] = dict(rows[0], id=20, url=item(20)["url"], price=120000)
            if number == 1 and calls[number] > 1:
                rows[-1]["price"] = 120000
            return page(number, rows, 5, 100)

        header, *rows = sales.address_sales(fetch, TIME)
        self.assertEqual(header["total"], 99)
        self.assertEqual(rows[19]["price_eur"], "120000.00")
        self.assertEqual(calls, {1: 2, 2: 2, 3: 1, 4: 1, 5: 1})

    def test_resume_rechecks_first_page_and_reuses_middle(self):
        calls = Counter()

        def fetch(url):
            number = int(url.split("=")[-1])
            calls[number] += 1
            if number == 3 and calls[number] == 1:
                raise recovery.Recoverable("offline")
            rows = [dict(item(i), operation_id=1, estateTypeLabel="Двустаен апартамент")
                    for i in range(number * 20 - 19, number * 20 + 1)]
            return page(number, rows, 3, 60)

        with TemporaryDirectory() as directory:
            cache = Path(directory)
            with self.assertRaises(recovery.Recoverable):
                sales.address_sales(fetch, TIME, cache)
            header, *_ = sales.address_sales(fetch, TIME, cache)
            self.assertEqual(header["total"], 60)
            self.assertEqual(calls, {1: 2, 2: 1, 3: 2})
            self.assertFalse((cache / "address.start").exists())

    def test_district_deferred_once(self):
        calls = []

        def load(url):
            calls.append(url.split("/")[-1])
            if len(calls) == 1:
                raise recovery.Recoverable("timeout")
            return 1, [sample(100 + len(calls), floor=len(calls))]

        header, *_ = imot.collect({"a": 1, "b": 1}, load, TIME, True)
        self.assertEqual(calls, ["a", "b", "a"])
        self.assertEqual(header["total"], 2)

    def test_backoff_respects_retry_after(self):
        delays = []
        def respond(request):
            if request.url.path == "/robots.txt":
                return httpx.Response(200, text="User-agent: *\nAllow: /")
            return httpx.Response(429, headers={"Retry-After": "12"})

        with httpx.Client(transport=httpx.MockTransport(respond)) as client:
            reader = address.Reader(client, delays.append, sales=True)
            with self.assertRaisesRegex(recovery.Recoverable, "HTTP 429"):
                reader.fetch(address.ROOT + "/sale")
        self.assertEqual(len(delays), 11)
        for actual, minimum in zip(delays[1::2], [12, 15, 30, 60, 120]):
            self.assertGreaterEqual(actual, minimum)

    def test_expired_checkpoint_is_ignored(self):
        with TemporaryDirectory() as directory:
            cache = Path(directory)
            (cache / "sale.start").write_text("2000-01-01T00:00:00+00:00")
            path = cache / "page"
            path.write_text("[1]")
            os.utime(path, (1000000000, 1000000000))
            observed = recovery.start(cache, "sale")
            self.assertEqual(recovery.checkpoint(path, observed, lambda: [2]), [2])

    def test_bounded_recovery(self):
        def fail(cache):
            raise recovery.Recoverable("offline")

        def invalid_scope(cache):
            raise ValueError("scope")

        delays = []
        with TemporaryDirectory() as directory, patch.dict(os.environ, SALES_CHECKPOINT_DIR=directory):
            with self.assertRaises(recovery.Recoverable):
                recovery.collect(fail, "imot_sale", sleep=delays.append)
            self.assertEqual(delays, [600, 1800])
            with self.assertRaisesRegex(ValueError, "scope"):
                recovery.collect(invalid_scope, "imot_sale", sleep=delays.append)
            self.assertEqual(delays, [600, 1800])
