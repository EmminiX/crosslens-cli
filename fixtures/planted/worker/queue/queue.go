// Package queue hands finished jobs to the worker.
package queue

import "sample.invalid/worker/payments"

// Job is one finished unit of work that has to be paid for.
type Job struct {
	ID      string
	Account string
	Cents   int64
}

// Jobs returns the channel of finished jobs.
func Jobs() <-chan Job {
	ch := make(chan Job)
	close(ch)
	return ch
}

// Settle charges the account of a finished job, retrying a failed charge.
func Settle(client *payments.Client, job Job) error {
	return payments.Do(3, func() error {
		return client.Charge(job.Account, job.Cents)
	})
}
