"""Create items."""
from service import models
from service.web import route
from validation.schemas import ITEM_SCHEMA


@route("POST", "/items", schema=ITEM_SCHEMA)
def create_item(request):
    payload = request.body
    record = models.Record(payload["name"], request.user.id, request.user.id, payload)
    models.add(record)
    return {"status": 201, "id": record.id}
