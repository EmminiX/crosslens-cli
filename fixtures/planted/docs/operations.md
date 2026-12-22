# Operations notes

Run the web application and the worker as two processes. Both read their settings from the
environment. The worker retries failed jobs a few times before it gives up.

Logs go to standard output and are collected by the host.
