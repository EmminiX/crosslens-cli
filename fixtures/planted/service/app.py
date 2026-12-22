"""Application factory. Authentication is applied here, to every route that is not public."""
from service import auth, middleware, web
from service import attachments, invoices, items, login, objects  # noqa: F401
from service import passwords, redirects, reports, webhooks  # noqa: F401

PUBLIC_PATHS = {"/login", "/password/reset", "/webhooks/inbound", "/health"}


def create_app():
    app = web.App()
    app.add_middleware(middleware.require_auth(auth.authenticate, PUBLIC_PATHS))
    app.add_middleware(middleware.pace_gate())
    return app
