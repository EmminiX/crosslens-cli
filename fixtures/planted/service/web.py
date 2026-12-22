"""Tiny routing layer for the sample service."""
from validation.schemas import check

ROUTES = {}


class Request:
    def __init__(self, method, path, headers=None, query=None, body=None, client="local"):
        self.method = method
        self.path = path
        self.headers = headers or {}
        self.query = query or {}
        self.body = body or {}
        self.client = client
        self.user = None


def route(method, path, schema=None):
    def register(handler):
        ROUTES[(method, path)] = (handler, schema)
        return handler
    return register


class App:
    def __init__(self):
        self.layers = []

    def add_middleware(self, layer):
        self.layers.append(layer)

    def handle(self, request):
        def call(req):
            handler, schema = ROUTES[(req.method, req.path)]
            if schema is not None:
                problems = check(schema, req.body)
                if problems:
                    return {"status": 422, "errors": problems}
            return handler(req)

        chain = call
        for layer in reversed(self.layers):
            chain = (lambda current, nxt: lambda req: current(req, nxt))(layer, chain)
        return chain(request)
