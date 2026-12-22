"""Record routes."""
from service import models
from service.web import route


@route("GET", "/objects")
def list_objects(request):
    # List routes only ever return the caller's own records.
    records = models.list_for_owner(request.user.id)
    return {"items": [r.payload for r in records]}


@route("GET", "/objects/summary")
def summary(request):
    records = models.list_for_owner(request.user.id)
    return {"count": len(records)}


@route("GET", "/objects/<object_id>/export")
def export_object(request, object_id):
    record = models.get(object_id)
    return {"id": record.id, "data": record.payload}
