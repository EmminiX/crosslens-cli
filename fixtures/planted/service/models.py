"""In-memory records for the sample service. Every record has one owner and one tenant."""

OBJECTS = {}
USERS = {}
RESET_TOKENS = {}


class User:
    def __init__(self, user_id, name, address, password_hash):
        self.id = user_id
        self.name = name
        self.address = address
        self.password_hash = password_hash


class Record:
    def __init__(self, record_id, owner_id, tenant_id, payload):
        self.id = record_id
        self.owner_id = owner_id
        self.tenant_id = tenant_id
        self.payload = payload


def add(record):
    OBJECTS[record.id] = record
    return record


def get(record_id):
    return OBJECTS[record_id]


def list_for_owner(owner_id):
    return [r for r in OBJECTS.values() if r.owner_id == owner_id]


def find_user(name):
    return USERS.get(name)


def find_user_by_address(address):
    for user in USERS.values():
        if user.address == address:
            return user
    return None


def store_reset_token(user_id, token):
    RESET_TOKENS[user_id] = token
