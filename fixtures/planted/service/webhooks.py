"""Inbound webhook receiver."""
import hashlib
import hmac

from service import config
from service.web import route


def handle_event(event):
    return event.get("type")


@route("POST", "/webhooks/inbound")
def inbound(request):
    secret = config.WEBHOOK_SECRET
    if secret:
        expected = hmac.new(secret.encode(), request.raw_body, hashlib.sha256).hexdigest()
        if not hmac.compare_digest(expected, request.headers.get("X-Signature", "")):
            return {"status": 401}
    handle_event(request.body)
    return {"status": 200}
