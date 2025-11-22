package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/levifitzpatrick1/go-nt4"
)

const BaseStoragePath = "./recordings"

func main() {
	teamNumber := flag.Int("team", 0, "Team Number. Empty for Sim.")
	forceRecord := flag.Bool("force", false, "Force recording mode")
	flag.Parse()

	var robotAddress string
	if *teamNumber == 0 {
		robotAddress = "127.0.0.1"
	} else {
		robotAddress = nt4.TeamNumberToAddress(*teamNumber)
	}
	log.Printf("Target: %s", robotAddress)

	opts := nt4.DefaultClientOptions(robotAddress)
	opts.Identity = "Recorder"
	opts.OnConnect = func() { log.Println("NT4 Connected") }
	opts.OnDisconnect = func() { log.Println("NT4 Disconnected") }

	client := nt4.NewClient(opts)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		sigChan := make(chan os.Signal, 1)
		signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
		<-sigChan
		log.Println("\nShutdown signal received...")
		cancel()
	}()

	if *forceRecord {
		broadcastRecordState(true)
	}

	var wasFMSAttached bool = false

	client.SubscribeWithPrefix("/FMSInfo/", func(topic *nt4.Topic, ts int64, val any) {
		if *forceRecord {
			return
		}

		if topic.Name == "/FMSInfo/FMSControlData" {
			floatVal, ok := val.(float64)
			if !ok {
				return
			}
			controlWord := int64(floatVal)

			isAttached := isFMSAttached(controlWord)

			if isAttached && !wasFMSAttached {
				log.Println(">> MATCH CYCLE DETECTED (FMS Connected). Starting Recording.")
				broadcastRecordState(true)
			} else if !isAttached && wasFMSAttached {
				log.Println("<< MATCH CYCLE ENDED (FMS Disconnected). Stopping Recording.")
				broadcastRecordState(false)
			}

			wasFMSAttached = isAttached
		}
	})

	client.SubscribeWithPrefix("/CameraPublisher/", func(topic *nt4.Topic, ts int64, val any) {
		findCams(ctx, client, topic, val)
	})

	go func() {
		if err := client.ConnectWithRetry(ctx); err != nil {
			if ctx.Err() == nil {
				log.Fatalf("Connect failed: %v", err)
			}
		}
	}()

	<-ctx.Done()
	time.Sleep(500 * time.Millisecond)
	log.Println("Exited.")
}
