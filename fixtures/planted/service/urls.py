"""Helpers for building redirects."""
from urllib.parse import urlparse

ALLOWED_HOSTS = {"app.example.org"}


def _restrict(target):
    parsed = urlparse(target)
    if parsed.scheme or parsed.netloc:
        if parsed.netloc not in ALLOWED_HOSTS:
            return "/"
    if not parsed.path.startswith("/"):
        return "/"
    if parsed.path.startswith("//"):
        return "/"
    return target


def redirect_to(target):
    return {"status": 302, "location": _restrict(target)}
