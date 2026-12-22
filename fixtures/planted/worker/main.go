// Command worker settles payments for finished jobs.
package main

import (
	"log"

	"sample.invalid/worker/payments"
	"sample.invalid/worker/queue"
)

func main() {
	client := payments.NewClient("https://payments.example.org")
	for job := range queue.Jobs() {
		if err := queue.Settle(client, job); err != nil {
			log.Printf("job %s failed: %v", job.ID, err)
		}
	}
}
