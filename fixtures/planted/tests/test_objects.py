"""Record route tests."""
from service import models


def test_list_for_owner_filters():
    models.add(models.Record("r1", "u1", "t1", {"k": 1}))
    models.add(models.Record("r2", "u2", "t1", {"k": 2}))
    assert [r.id for r in models.list_for_owner("u1")] == ["r1"]
