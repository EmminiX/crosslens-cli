"""Token authentication. Clients send the token in the Authorization header. No cookies are set."""
import hashlib

TOKENS = {}


def authenticate(request):
    header = request.headers.get("Authorization", "")
    if not header.startswith("Bearer "):
        return None
    return TOKENS.get(header[len("Bearer "):])


def verify_password(user, password):
    digest = hashlib.sha256((user.name + password).encode()).hexdigest()
    return digest == user.password_hash
