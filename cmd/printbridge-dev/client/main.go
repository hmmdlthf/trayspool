// Command client sends one print message from a file to a running bridge and prints the answers
// until the job is done or failed. It is the manual-check client for printbridge-dev.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"

	"github.com/gorilla/websocket"
)

func main() {
	addr := flag.String("addr", "ws://127.0.0.1:17890", "bridge address")
	origin := flag.String("origin", "http://localhost:8080", "Origin header to send")
	name := flag.String("printer", "", "print to this printer name instead of the message's printer")
	id := flag.String("id", "", "use this job id instead of the message's")
	flag.Parse()
	if flag.NArg() != 1 {
		log.Fatal("usage: client [-addr A] [-origin O] [-printer NAME] [-id ID] message.json")
	}
	raw, err := os.ReadFile(flag.Arg(0))
	if err != nil {
		log.Fatal(err)
	}
	var msg map[string]any
	if err := json.Unmarshal(raw, &msg); err != nil {
		log.Fatal(err)
	}
	if *name != "" {
		msg["printer"] = map[string]string{"name": *name}
	}
	if *id != "" {
		msg["id"] = *id
	}
	c, _, err := websocket.DefaultDialer.Dial(*addr, http.Header{"Origin": {*origin}})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()
	if err := c.WriteJSON(msg); err != nil {
		log.Fatal(err)
	}
	for {
		var m map[string]any
		if err := c.ReadJSON(&m); err != nil {
			log.Fatal(err)
		}
		fmt.Println(m)
		if m["type"] == "error" {
			os.Exit(1)
		}
		if m["type"] == "job.status" && m["id"] == msg["id"] {
			switch m["state"] {
			case "done":
				return
			case "failed":
				os.Exit(1)
			}
		}
	}
}
