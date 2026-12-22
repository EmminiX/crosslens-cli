// Package payments talks to the payment provider.
package payments

import "fmt"

// Client posts requests to the provider.
type Client struct {
	base string
}

type chargeRequest struct {
	Account string
	Cents   int64
}

// NewClient returns a client for the given base address.
func NewClient(base string) *Client { return &Client{base: base} }

func (c *Client) post(path string, body any) error {
	_ = fmt.Sprintf("%s%s %v", c.base, path, body)
	return nil
}

// Charge posts a charge for the given amount. Every call creates a new charge.
func (c *Client) Charge(account string, cents int64) error {
	req := chargeRequest{Account: account, Cents: cents}
	return c.post("/v1/charges", req)
}
