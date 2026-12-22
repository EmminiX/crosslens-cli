"""Request schemas and the checker that enforces them."""

ITEM_SCHEMA = {"name": str, "quantity": int}


def check(schema, body):
    problems = []
    for field, kind in schema.items():
        if field not in body:
            problems.append(f"{field} is required")
        elif not isinstance(body[field], kind):
            problems.append(f"{field} must be {kind.__name__}")
    return problems
