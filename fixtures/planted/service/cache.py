"""A small in-process cache."""

_store = {}


def cache_key(namespace, name):
    return f"{namespace}:{name}"


def get(namespace, name):
    return _store.get(cache_key(namespace, name))


def put(namespace, name, value):
    _store[cache_key(namespace, name)] = value
    return value
