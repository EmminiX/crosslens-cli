"""Daily totals."""
from service import cache, models
from service.web import route


@route("GET", "/reports/daily")
def daily_report(request):
    cached = cache.get("report", "daily-totals")
    if cached is not None:
        return cached
    totals = {"records": len(models.OBJECTS)}
    return cache.put("report", "daily-totals", totals)
