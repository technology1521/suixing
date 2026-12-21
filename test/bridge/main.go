// Local test driver for test/shared_linux.py. Never reads a pairing file.
package main

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"os"

	"codexmobile/internal/codex"
	"codexmobile/internal/rpc"
)

func main() {
	if os.Getenv("CODEX_HOME") == "" || os.Getenv("CODEX_HOME") != os.Getenv("HOME")+"/codex-home" {
		log.Fatal("test requires an isolated fixture home")
	}
	ctx := context.Background()
	c, err := codex.New(ctx, nil, true)
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()
	in, out := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	for {
		var request rpc.Request
		if err := in.Decode(&request); err == io.EOF {
			return
		} else if err != nil {
			log.Fatal(err)
		}
		if err := out.Encode(c.Handle(ctx, request)); err != nil {
			log.Fatal(err)
		}
	}
}
