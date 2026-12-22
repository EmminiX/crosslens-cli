"""Redirect after sign in."""
from service import urls
from service.web import route


@route("GET", "/go")
def go(request):
    target = request.query.get("next", "/")
    return urls.redirect_to(target)
