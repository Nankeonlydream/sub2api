#!/usr/bin/env python3
"""Diff ZenVeo's video inventory. Read-only unless --write or --mapping-out is given."""
import argparse
import json
import os
import re
import sys
from pathlib import Path
from urllib.error import URLError
from urllib.request import HTTPRedirectHandler, Request, build_opener

ROOT = Path(__file__).resolve().parents[1]
ORIGIN = 'https://zenveo.vip'
PRICING = ORIGIN + '/api/pricing'
CATALOG = ROOT / 'backend/internal/service/zenveo_video_catalog.json'
RESOLUTIONS = {'480': '480p', '480p': '480p', '720': '720p', '720p': '720p',
               '768': '768p', '768p': '768p', '1080': '1080p', '1080p': '1080p', '2k': '2k', '4k': '4k'}
RESOLUTION_TOKEN = r'(480p|720p|768p?|1080p|2k|4k)'
TIER = r'tier\("([^"\n]+)", u\("(video_count|video_seconds)"\) \* (\d+(?:\.\d+)?)\)'
SELECTOR = r'u\("resolution"\) == "([^"\n]+)" \? '
# Confirmed in the upstream video parameter picker for this one model. Keep
# the override scoped to its exact upstream model ID because other lines may
# support a different set of ratios.
ASPECT_RATIO_OVERRIDES = {
    '按条sd2.0-720': ['16:9', '9:16', '1:1', '4:3', '3:4', '21:9'],
}


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def get_json(url, key=None):
    headers = {'Accept': 'application/json'}
    if key:
        headers['Authorization'] = f'Bearer {key}'
    with build_opener(NoRedirect()).open(Request(url, headers=headers), timeout=20) as response:
        return json.loads(response.read(4 << 20))


def model_ids(body):
    rows = body.get('data') if isinstance(body, dict) else None
    if not isinstance(rows, list) or not rows or any(
        not isinstance(row, dict) or not isinstance(row.get('id'), str) or not row['id'].strip() for row in rows
    ):
        raise ValueError('模型接口未返回可信的非空 data[].id 列表')
    ids = {row['id'] for row in rows}
    if len(ids) != len(rows) or body.get('has_more') or body.get('nextPageToken'):
        raise ValueError('模型列表重复或分页，不能据此更新映射')
    return ids


def valid_id(value):
    return (isinstance(value, str) and bool(value) and len(value.encode()) <= 190 and
            not value.startswith('models/') and not any(c.isspace() or c in '*\x00' or ord(c) < 32 or ord(c) == 127 for c in value))


def tariff(expr, resolution):
    # Parse only known fixed-price shapes, never evaluate upstream expressions.
    base = re.fullmatch(TIER, expr)
    if base and base[1] == 'base' and float(base[3]) > 0:
        return base[2], float(base[3])
    parts = expr.split(' : ')
    selected = {}
    for part in parts[:-1]:
        branch = re.fullmatch(SELECTOR + TIER, part)
        if not branch or branch[1] != branch[2] or branch[1].lower() in selected:
            return None
        selected[branch[1].lower()] = (branch[3], float(branch[4]))
    fallback = re.fullmatch(TIER, parts[-1])
    if selected and fallback and fallback[1].lower() not in selected:
        selected[fallback[1].lower()] = (fallback[2], float(fallback[3]))
        rate = selected.get(resolution)
        if rate and rate[1] > 0:
            return rate
    return None


def classify(row):
    model = row['model_name']
    desc = row.get('description') or ''
    explicit = row.get('allowed_resolutions') or []
    prose = re.search(r'(?<![\w.])' + RESOLUTION_TOKEN + r'(?!\w)', desc, re.I)
    suffix = re.search(r'-(480p?|720p?|768p?|1080p?|2k|4k)$', model, re.I)
    if model.lower().startswith(('h3-', 'minimax', 'kling', 'happywan', '按条happywan', '按条haapywan')):
        return None, '非 Seedance 系列，不在本次迁移范围内'
    if len(explicit) == 1:
        resolution = RESOLUTIONS.get(explicit[0].lower())
    elif explicit:
        return None, '多个分辨率，需确认各档参数及价格'
    elif prose:
        resolution = RESOLUTIONS.get(prose[1].lower())
        if suffix and RESOLUTIONS.get(suffix[1].lower()) != resolution:
            return None, '型号后缀与说明所列分辨率冲突，目录没有明确档位'
    else:
        resolution = RESOLUTIONS.get(suffix[1].lower()) if suffix else None
    if resolution and any(RESOLUTIONS.get(match[1].lower()) != resolution for match in (prose, suffix) if match):
        return None, '型号、说明与指定的分辨率冲突，需核实'
    rate = tariff(row.get('billing_expr') or '', resolution)
    if rate is None:
        return None, '公开目录没有可确认的按次／按秒适用价'
    seconds = re.search(r'(\d+)\s*[-–~～]\s*(\d+)\s*(?:秒|s\b)', desc, re.I)
    if not resolution or not seconds or not 1 <= int(seconds[1]) <= int(seconds[2]) <= 120:
        return None, '缺少明确的分辨率或可用时长范围'
    limits = [re.search(r'(\d+)\s*' + label, desc) for label in ('图', '视', '音')]
    image_limit, video_limit, audio_limit = [int(match[1]) if match else 0 for match in limits]
    if max(image_limit, video_limit, audio_limit) > 100:
        return None, '素材数量超过当前安全上限'
    entry = {
        'upstream_model': model,
        'model': 'zenveo-' + model.lower(),
        'name': model + ' · ZenVeo',
        'note': f'ZenVeo · {resolution} · {seconds[1]}–{seconds[2]} 秒' + (f' · 最多 {image_limit} 张参考图' if image_limit else ''),
        'resolution': resolution,
        'min_seconds': int(seconds[1]),
        'max_seconds': int(seconds[2]),
        'per_request': rate[0] == 'video_count',
        'max_reference_images': image_limit,
        'max_reference_videos': video_limit,
        'max_reference_audios': audio_limit,
        'upstream_unit_price': rate[1],
    }
    ratios = ASPECT_RATIO_OVERRIDES.get(model.casefold())
    if ratios:
        entry['aspect_ratios'] = list(ratios)
    return entry, None


def snapshot(body):
    if body.get('success') is not True or not isinstance(body.get('data'), list):
        raise ValueError('ZenVeo 定价目录读取失败；保留已知快照')
    entries, pending, seen = [], [], set()
    for row in body['data']:
        if 'openai-video' not in row.get('supported_endpoint_types', []) or not {'default', 'all'}.intersection(row.get('enable_groups', [])):
            continue
        name = row.get('model_name')
        if not valid_id(name) or name.lower() in seen:
            raise ValueError('目录出现非法或重复的模型 ID；保留已知快照')
        seen.add(name.lower())
        entry, reason = classify(row)
        if entry:
            entries.append(entry)
        else:
            pending.append({'upstream_model': name, 'reason': reason})
    if not entries:
        raise ValueError('目录没有可配置的视频模型；保留已知快照')
    by_model = lambda row: row['upstream_model'].lower()
    return {'source': PRICING, 'entries': sorted(entries, key=by_model), 'pending': sorted(pending, key=by_model)}


def inventory(data):
    return {row['upstream_model']: row for row in data['entries'] + data['pending'] + data.get('unconfirmed', [])}


def reconcile(old, new, visible=None):
    before, after = inventory(old), inventory(new)
    added = after.keys() - before.keys()
    missing = before.keys() - after.keys()
    changed = {model for model in before.keys() & after.keys() if before[model] != after[model]}
    removed = {model for model in missing if visible is not None and model not in visible}
    return {'added': sorted(added), 'changed': sorted(changed), 'removed': sorted(removed),
            'unconfirmed_missing': sorted(missing - removed)}


def dump(path, data):
    # Files only contain model IDs and metadata, never credentials.
    tmp = path.with_suffix(path.suffix + '.tmp')
    tmp.write_text(json.dumps(data, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    tmp.replace(path)


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--write', action='store_true', help='更新仓库的 ZenVeo 目录，不写数据库')
    p.add_argument('--keep-missing', action='store_true', help='保留公开列表缺失的历史记录，暂停新映射，不删除')
    p.add_argument('--mapping-out', type=Path, help='导出白名单（要求环境变量 ZENVEO_API_KEY；不包含密钥）')
    p.add_argument('--legacy-models', type=Path, help='用已验证的旧上游 /v1/models JSON 对比 11 月 YeePay 历史目录；不自动删除')
    args = p.parse_args()
    key = os.environ.get('ZENVEO_API_KEY', '').strip()
    if args.mapping_out and not key:
        p.error('--mapping-out 需要已授权的 ZENVEO_API_KEY')
    old = json.loads(CATALOG.read_text(encoding='utf-8')) if CATALOG.exists() else {'entries': [], 'pending': []}
    new = snapshot(get_json(PRICING))
    visible = model_ids(get_json(ORIGIN + '/v1/models', key)) if key else None
    changes = reconcile(old, new, visible)
    plan = {'public_video_models': len(inventory(new)), 'catalog_entries': len(new['entries']),
            **changes, 'pending': new['pending']}
    if visible is not None:
        mapping = {row['model']: row['upstream_model'] for row in new['entries'] if row['upstream_model'] in visible}
        if not mapping:
            raise ValueError('该 Key 没有看到任何已配置的视频模型；未更新目录或映射')
        plan['available_to_key'] = len(mapping)
        plan['not_visible_to_key'] = sorted(inventory(new).keys() - visible)
    legacy = ROOT / 'docs/seedance-catalog-2026-11-14.json'
    if args.legacy_models and not legacy.exists():
        raise ValueError('未找到本地 11 月 14 日旧站快照')
    previous = json.loads(legacy.read_text(encoding='utf-8')) if legacy.exists() else {'models': []}
    active = {row['upstream_model'].lower(): row['upstream_model'] for row in new['entries']}
    plan['legacy_name_matches_only'] = {row['upstream_id']: active[row['upstream_id'].lower()]
                                        for row in previous['models'] if row['upstream_id'].lower() in active}
    if args.legacy_models:
        known = {row['upstream_id'].lower() for row in previous['models']}
        live = {model.lower(): model for model in model_ids(json.loads(args.legacy_models.read_text(encoding='utf-8')))}
        plan['yeepay_vs_2026_11_14'] = {'new_ids_to_classify': sorted(live[model] for model in live.keys() - known),
                                        'missing_ids_to_verify': sorted(known - live.keys())}
    print(json.dumps(plan, ensure_ascii=False, indent=2))
    if args.write and changes['unconfirmed_missing']:
        if not args.keep_missing:
            raise ValueError('旧条目只在公开目录缺失；可用 --keep-missing 保留历史记录并暂停新映射')
        prior = inventory(old)
        new['unconfirmed'] = [prior[name] for name in changes['unconfirmed_missing']]
    if args.write and len(changes['removed']) > max(3, len(inventory(old)) // 4):
        raise ValueError('单次下架过多；请人工核对上游，避免误删')
    if args.write:
        dump(CATALOG, new)
    if args.mapping_out:
        dump(args.mapping_out, mapping)


if __name__ == '__main__':
    try:
        main()
    except (OSError, URLError, ValueError, TypeError, KeyError, AttributeError) as exc:
        sys.exit(f'同步未完成：{exc}')
