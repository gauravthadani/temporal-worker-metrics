package metrics

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

type Request struct {
	ReadFile           bool
	ScheduledTimeNanos int64
	FileName           string
}

func Workflow(ctx workflow.Context, req Request) error {
	ao := workflow.ActivityOptions{
		StartToCloseTimeout: 100 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{},
	}

	fmt.Println("***************** is replaying")
	fmt.Println(req.FileName)
	fmt.Println("***************** is replaying")
	ctx = workflow.WithActivityOptions(ctx, ao)

	logger := workflow.GetLogger(ctx)
	logger.Info("Metrics workflow started.")

	workflow.GetMetricsHandler(ctx).
		WithTags(map[string]string{
			"workflow-id": workflow.GetInfo(ctx).WorkflowExecution.ID,
		}).Counter("my_test_counter").Inc(1)

	workflow.Go(ctx, func(ctx workflow.Context) {
		ch := workflow.GetSignalChannel(ctx, "noop")
		for {
			var payload any
			ch.Receive(ctx, &payload)
			logger.Info("Received noop signal.", "Payload", payload)
		}
	})

	workflow.Go(ctx, func(ctx workflow.Context) {
		ch := workflow.GetSignalChannel(ctx, "run")
		for {
			var payload RunPayload
			ch.Receive(ctx, &payload)

			// Pick via SideEffect so the choice is recorded and replays deterministically.
			var idx int
			_ = workflow.SideEffect(ctx, func(ctx workflow.Context) any {
				return rand.Intn(len(RandomActivities))
			}).Get(&idx)

			act := RandomActivities[idx]
			logger.Info("Received run signal, running random activity.", "Index", idx, "Payload", payload)
			if err := workflow.ExecuteActivity(ctx, act, payload).Get(ctx, nil); err != nil {
				logger.Error("Random activity failed.", "Index", idx, "Error", err)
			}
		}
	})

	err := workflow.ExecuteActivity(ctx, Activity, req).Get(ctx, nil)
	if err != nil {
		logger.Error("Activity failed.", "Error", err)
		return err
	}

	err = workflow.Await(ctx, func() bool {
		return false
	})
	if err != nil {
		return err
	}

	logger.Info("Metrics workflow completed. New")
	return nil
}

type Response struct {
	Result string
}

func Activity(ctx context.Context, req Request) (Response, error) {
	logger := activity.GetLogger(ctx)

	var err error
	metricsHandler := activity.GetMetricsHandler(ctx)
	metricsHandler = recordActivityStart(metricsHandler, "metrics.Activity", req.ScheduledTimeNanos)

	b, err := os.ReadFile(fmt.Sprintf("./resources/%s", req.FileName))
	if err != nil {
		logger.Error("Failed to read file.", "Error", err)
		return Response{}, err
	}
	text := string(b)

	startTime := time.Now()
	time.Sleep(time.Second * 8)
	defer func() { recordActivityEnd(metricsHandler, startTime, err) }()

	logger.Info("Metrics reported.")
	return Response{Result: text}, err
}

// RunPayload is the "run" signal payload, passed through as the random activity's input.
type RunPayload struct {
	Message string
	Data    map[string]any
}

// RandomActivities is the pool the "run" signal picks from.
var RandomActivities = []any{SleepActivity, ComputeActivity, FlakyActivity}

func SleepActivity(ctx context.Context, p RunPayload) (string, error) {
	d := time.Duration(1+rand.Intn(5)) * time.Second
	time.Sleep(d)
	activity.GetLogger(ctx).Info("SleepActivity done.", "Slept", d, "Payload", p)
	return fmt.Sprintf("%s: slept %s", p.Message, d), nil
}

func ComputeActivity(ctx context.Context, p RunPayload) (int, error) {
	n := 1000000 + rand.Intn(1000000)
	sum := 0
	for i := 0; i < n; i++ {
		sum += i % 7
	}
	activity.GetLogger(ctx).Info("ComputeActivity done.", "N", n, "Sum", sum, "Payload", p)
	return sum, nil
}

func FlakyActivity(ctx context.Context, p RunPayload) (string, error) {
	if rand.Intn(2) == 0 {
		return "", fmt.Errorf("flaky failure on attempt %d", activity.GetInfo(ctx).Attempt)
	}
	activity.GetLogger(ctx).Info("FlakyActivity succeeded.", "Payload", p)
	return p.Message, nil
}
