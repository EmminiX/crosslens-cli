"""Session tokens."""
import secrets
import time

from service import auth, config


def issue(user):
    token = secrets.token_urlsafe(24)
    auth.TOKENS[token] = user
    expires = time.time() + config.SESSION_TTL_SECONDS
    return {"token": token, "expires": expires}
