// Command fakepenpot answers the few API calls the backup makes.
package main

import (
	"archive/zip"
	"io"
	"log"
	"net/http"
)

const (
	file  = "aaaaaaaa-0000-0000-0000-000000000001"
	asset = "bbbbbbbb-0000-0000-0000-000000000002"
)

func main() {
	mux := http.NewServeMux()
	text := func(path, body string) {
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, body) })
	}
	text("POST /api/rpc/command/get-all-projects", `[{"id":"p","name":"Site","teamName":"Team"}]`)
	text("POST /api/rpc/command/get-project-files", `[{"id":"`+file+`","name":"Home","revn":1}]`)
	text("POST /api/rpc/command/export-binfile", "event: end\ndata: {\"~#uri\":\"https://public.example/assets/by-id/"+asset+"\"}\n\n")
	mux.HandleFunc("GET /assets/by-id/"+asset, func(w http.ResponseWriter, _ *http.Request) {
		zw := zip.NewWriter(w)
		for name, body := range map[string]string{"manifest.json": `{"version":1}`, "files/a.json": `{"b":2,"a":1}`} {
			e, _ := zw.Create(name)
			io.WriteString(e, body)
		}
		zw.Close()
	})
	log.Fatal(http.ListenAndServe(":9001", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Token e2e-penpot-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	})))
}
