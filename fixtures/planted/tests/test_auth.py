"""Authentication tests."""
from service import auth

# Documented test vector for the token format described in docs/api.md. It is public, was never
# issued to a client and is only read by this test.
TEST_VECTOR_SECRET = "docs-test-vector-secret-0000"


def test_missing_header_is_rejected():
    class FakeRequest:
        headers = {}

    assert auth.authenticate(FakeRequest()) is None


def test_vector_is_not_a_live_token():
    assert TEST_VECTOR_SECRET not in auth.TOKENS
