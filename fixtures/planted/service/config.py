"""Settings read once at start."""
import os

SESSION_TTL_SECONDS = 60 * 60 * 24 * 30
WEBHOOK_SECRET = os.environ.get("WEBHOOK_SECRET", "")
DATABASE_URL = os.environ.get("DATABASE_URL", "memory://")
