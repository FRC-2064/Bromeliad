package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/levifitzpatrick1/go-nt4"
)

var storagePath = "./recordings"

func main() {
	teamNumberStr := os.Getenv("TEAM_NUMBER")
	var robotAddress string

	if teamNumberStr == "" {
		fmt.Println("TEAM_NUMBER not set. Defaulting to Simulation (127.0.0.1)")
		robotAddress = "127.0.0.1"
	} else {
		teamInt, err := strconv.Atoi(teamNumberStr)
		if err != nil {
			log.Fatalf("Invalid TEAM_NUMBER provided (%s): %v", teamNumberStr, err)
		}
		fmt.Printf("Starting Bromeliad Service for Team %d...\n", teamInt)
		robotAddress = nt4.TeamNumberToAddress(teamInt)
	}

	envStorage := os.Getenv("RECORDING_PATH")
	if envStorage != "" {
		storagePath = envStorage
	}
	log.Printf("Recording storage path set to: %s", storagePath)

	forceRecord := flag.Bool("force", false, "Force recording mode")
	flag.Parse()

	log.Printf("Target NetworkTables: %s", robotAddress)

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
