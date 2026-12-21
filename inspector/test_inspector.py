import json
import sqlite3
import unittest
from unittest.mock import patch, Mock

import agent
import inspector
from rules import inspect


def offer(i, **kwargs):
    return dict(dict(source='address', offer_id=i, property_type='Магазин',
                     neighborhood='private district', floor=1, area_sqm=100, price_eur=1000),
                **kwargs)


def output(items):
    return json.dumps({'type': 'text', 'part': {'text': json.dumps(items)}})


class Tests(unittest.TestCase):
    def setUp(self):
        self.db = sqlite3.connect(':memory:')
        self.db.row_factory = sqlite3.Row
        self.addCleanup(self.db.close)
        inspector.init(self.db)

    def test_distance_and_floor(self):
        a = offer(1, lat=42.7, lng=23.3)
        b = offer(2, source='bgproperties', property_type='Shop',
                  lat=42.7005, lng=23.3, area_sqm=103)
        self.assertEqual(len(list(inspect([a,b]))), 1)
        for change in (dict(floor=2), dict(area_sqm=104), dict(area_max_sqm=140),
                       dict(lat=42.71), dict(missing_count=1)):
            self.assertFalse(list(inspect([a, b | change])))

    def test_no_pin(self):
        self.assertEqual(len(list(inspect([offer(1),offer(2)]))), 1)
        for change in (dict(floor=None), dict(price_from=True), dict(price_usd=1000),
                       dict(area_max_sqm=120), dict(neighborhood=''), dict(price_eur=None)):
            self.assertFalse(list(inspect([offer(1, **change), offer(2, **change)])))

    def test_confirmed_unit(self):
        r = dict(status='unit_confirmed', unit_id='1', building_id='5', version='v1')
        flags = list(inspect([offer(1, resolution=r),offer(2, resolution=r, area_sqm=80)]))
        self.assertTrue(json.loads(flags[0][2])['confirmed_same_unit'])

    def test_outlier_minimum(self):
        rows = [offer(i) for i in range(9)] + [offer(10, price_eur=4500)]
        self.assertFalse(list(inspect(rows[1:])))
        self.assertEqual(json.loads(next(inspect(rows))[2])['times_district_median_per_sqm'],4.5)

    def test_relisting(self):
        old = offer(1, lifecycle='withdrawn')
        self.assertEqual(json.loads(next(inspect([offer(2)], [old]))[2])['rule'], 'Possible relisting')
        self.assertFalse(list(inspect([offer(1)], [old])))
        self.assertFalse(list(inspect([offer(2)], [offer(1, lifecycle='historical')])))

    def test_median_drift_preserves_review(self):
        rows = [offer(i) for i in range(9)] + [offer(10, price_eur=5000)]
        inspector.refresh(self.db, rows)
        key = self.db.execute('select id from flags').fetchone()[0]
        inspector.review(self.db, key, 'open', 'dismissed')
        inspector.refresh(self.db, rows + [offer(11)])
        row = self.db.execute('select * from flags where active').fetchone()
        self.assertEqual(row['decision'], 'dismissed')
        self.assertEqual(json.loads(row['facts'])['sample_size'], 11)

    def test_history(self):
        row = offer(1, history=[offer(1),offer(1,price_eur=3000)])
        self.assertEqual(json.loads(next(inspect([row]))[2])['rule'], 'Rent change')
        row['history'][1]['baseline'] = True
        self.assertFalse(list(inspect([row])))

    def test_reviews_and_stale(self):
        db = self.db
        rows = [offer(1), offer(2)]
        inspector.refresh(db, rows)
        key = db.execute('select id from flags').fetchone()[0]
        self.assertTrue(inspector.review(db,key,'open','dismissed'))
        self.assertFalse(inspector.review(db,key,'open','confirmed'))
        inspector.refresh(db, rows[::-1])
        self.assertEqual(db.execute('select decision from flags where active').fetchone()[0],'dismissed')
        self.assertTrue(inspector.review(db,key,'dismissed','open'))
        inspector.refresh(db, [offer(i,price_eur=1100) for i in (1,2)])
        self.assertFalse(inspector.review(db,key,'open','confirmed'))
        self.assertEqual(db.execute('select count(*) from flags where active').fetchone()[0],1)

    @patch('agent.subprocess.run')
    def test_free_only(self, run):
        flags = [offer(1),offer(2),offer(3,floor=2),offer(4,floor=2)]
        inspector.refresh(self.db,flags)
        run.side_effect = [Mock(returncode=1,stdout=''), Mock(returncode=0,stdout=output([
            {'priority':'low','note':'Verify unit numbers.'}]))]
        self.assertEqual(inspector.enrich(self.db),agent.MODELS[1])
        self.assertEqual(inspector.enrich(self.db),'Up to date')
        for call in run.call_args_list:
            args = call.args[0]
            self.assertTrue(args[args.index('-m')+1].endswith('-free'))
            self.assertNotIn('private district',args[-1])
            self.assertNotIn('offer_id',args[-1])
            self.assertNotIn('OPENCODE_API_KEY',call.kwargs['env'])

    @patch('agent.subprocess.run')
    def test_limit(self,run):
        inspector.refresh(self.db,[offer(1),offer(2)])
        run.return_value.stdout=json.dumps({'type':'error','error':{'status':429}})
        with self.assertRaises(agent.FreeLimit):
            inspector.enrich(self.db)
        self.assertEqual(run.call_count,1)
        self.assertIsNone(self.db.execute('select note from flags').fetchone()[0])

    def test_bad_output(self):
        for result in ('', output([]),output([{'priority':'danger','note':'drop'}])):
            with self.assertRaises(ValueError):
                agent.parse(result,1)
