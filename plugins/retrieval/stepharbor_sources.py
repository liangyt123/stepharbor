"""Merge trusted provider callbacks without taking ownership of their rights policy."""
from concurrent.futures import ThreadPoolExecutor
from itertools import zip_longest


def retrieve(primary, providers, *, excluded=(), score=None, target=6, events):
    """Run bounded fallback searches alongside independent secondary providers.

    Primary is an iterable of zero-argument query callbacks. Secondary callbacks
    return (rows, diagnostics). Each row needs a stable, nonempty source string.
    Providers own network limits, credentials and rights filtering.
    """
    if type(target) is not int or target < 1:
        raise ValueError("positive target required")
    denied = set(excluded)

    def eligible(rows):
        for row in rows:
            key = row["source"]
            if not isinstance(key, str) or not key:
                raise ValueError("missing source identity")
            if key in denied:
                events.append(["excluded_source", key])
            else:
                yield row

    with ThreadPoolExecutor(max_workers=2) as workers:
        jobs = [workers.submit(call) for call in providers]
        first = []
        unique = set()
        for query in primary:
            for item in eligible(query()):
                first.append(item)
                unique.add(item["source"])
            if len(unique) >= target:
                break
        if score is not None:
            first.sort(key=score, reverse=True)
        pools = [first]
        for job in jobs:
            rows, diagnostics = job.result()
            events.extend(diagnostics)
            pools.append(list(eligible(rows)))
    seen = set()
    for group in zip_longest(*pools):
        for item in group:
            if item is not None and item["source"] not in seen:
                seen.add(item["source"])
                yield item
