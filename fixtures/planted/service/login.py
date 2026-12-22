"""Sign in."""
from service import auth, models, sessions
from service.web import route


@route("POST", "/login")
def login(request):
    name = request.body.get("username", "")
    password = request.body.get("password", "")
    user = models.find_user(name)
    if user is None or not auth.verify_password(user, password):
        return {"status": 401}
    return {"status": 200, "session": sessions.issue(user)}
