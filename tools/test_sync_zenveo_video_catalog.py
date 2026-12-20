import unittest

import sync_zenveo_video_catalog as catalog


class ZenVeoAspectRatioOverrideTest(unittest.TestCase):
    def test_override_is_attached_to_the_confirmed_model_only(self):
        base = {
            'description': '720p · 5–15 秒 · 最多 9 张图',
            'billing_expr': 'tier("base", u("video_count") * 0.2)',
        }

        entry, reason = catalog.classify({**base, 'model_name': '按条sd2.0-720'})
        self.assertIsNone(reason)
        self.assertEqual(entry['aspect_ratios'], ['16:9', '9:16', '1:1', '4:3', '3:4', '21:9'])

        other, reason = catalog.classify({**base, 'model_name': '按条SD2.0-903'})
        self.assertIsNone(reason)
        self.assertNotIn('aspect_ratios', other)


if __name__ == '__main__':
    unittest.main()
