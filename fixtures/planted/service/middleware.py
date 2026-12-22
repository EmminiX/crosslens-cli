"""Shared middleware: the authentication guard and request pacing."""
import time

PACED_PATHS = {"/password/reset": (5, 60)}
_seen = {}


def require_auth(authenticate, public_paths):
    def guard(request, nxt):
        if request.path in public_paths:
            return nxt(request)
        user = authenticate(request)
        if user is None:
            return {"status": 401}
        request.user = user
        return nxt(request)
    return guard


def pace_gate():
    def gate(request, nxt):
        allowed = PACED_PATHS.get(request.path)
        if allowed is None:
            return nxt(request)
        count, window = allowed
        now = time.time()
        recent = [t for t in _seen.get(request.client, []) if now - t < window]
        if len(recent) >= count:
            return {"status": 429}
        recent.append(now)
        _seen[request.client] = recent
        return nxt(request)
    return gate
