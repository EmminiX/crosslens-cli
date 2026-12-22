"""Attachment routes."""
from service import models
from service.web import route


@route("GET", "/attachments/<attachment_id>")
def read_attachment(request, attachment_id):
    attachment = models.get(attachment_id)
    return {"status": 200, "name": attachment.payload.get("name")}


@route("POST", "/attachments/<attachment_id>/rename")
def rename_attachment(request, attachment_id):
    attachment = models.get(attachment_id)
    attachment.payload["name"] = request.body.get("name", "")
    return {"status": 200}
