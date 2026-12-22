"""Invoice routes."""
from service import models
from service.web import route


@route("POST", "/invoices/<invoice_id>/update")
def update_invoice(request, invoice_id):
    invoice = models.get(invoice_id)
    invoice.payload.update(request.body)
    return {"status": 200, "id": invoice.id}
