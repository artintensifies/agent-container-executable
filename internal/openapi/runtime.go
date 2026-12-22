package openapi

// runtimeSource is embedded into imported projects. It intentionally uses only
// the Go standard library so the resulting .acx payload has no runtime module
// download requirement.
const runtimeSource = `package main

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

type operation struct {
	name, method, path, description string
	parameters []map[string]any
	bodySchema map[string]any
	bodyRequired bool
}

var spec map[string]any
var operations []operation
var baseURL string

func obj(v any) map[string]any { m, _ := v.(map[string]any); return m }
func arr(v any) []any { a, _ := v.([]any); return a }
func str(v any) string { s, _ := v.(string); return s }
func main() {
	raw, err := os.ReadFile("acx.openapi.json")
	if err != nil { fatal(err) }
	if err := json.Unmarshal(raw, &spec); err != nil { fatal(err) }
	baseURL = strings.TrimRight(os.Getenv("ACX_API_BASE_URL"), "/")
	if baseURL == "" {
		servers := arr(spec["servers"])
		if len(servers) > 0 { baseURL = strings.TrimRight(str(obj(servers[0])["url"]), "/") }
	}
	if baseURL == "" { fatal(fmt.Errorf("no API base URL: set ACX_API_BASE_URL or define servers[0].url")) }
	if _, err := url.ParseRequestURI(baseURL); err != nil { fatal(fmt.Errorf("invalid API base URL: %w", err)) }
	loadOperations()
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]any{"status":"ok"}) })
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if len(operations)==0 { writeJSON(w, 503, map[string]any{"status":"not_ready"}); return }
		writeJSON(w, 200, map[string]any{"status":"ready","tools":len(operations)})
	})
	mux.HandleFunc("/.well-known/oauth-protected-resource", oauthResourceMetadataHandler)
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", oauthResourceMetadataHandler)
	mux.HandleFunc("/mcp", oauthMiddleware(policyMiddleware(mcpHandler)))
	addr := os.Getenv("ACX_LISTEN_ADDR")
	if addr == "" { addr = "127.0.0.1:7000" }
	fmt.Printf("ACX API container ready: %s\n", addr)
	fmt.Printf("MCP tools loaded: %d\n", len(operations))
	fmt.Printf("MCP http://%s/mcp\n", addr)
	if err := http.ListenAndServe(addr, mux); err != nil { fatal(err) }
}
func fatal(err error) { fmt.Fprintln(os.Stderr, "ACX:", err); os.Exit(1) }
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type","application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func loadOperations() {
	paths := obj(spec["paths"])
	for path, rawItem := range paths {
		item := obj(rawItem)
		for method, rawOp := range item {
			switch strings.ToLower(method) { case "get","post","put","patch","delete","head","options": default: continue }
			def := obj(rawOp)
			name := str(def["operationId"])
			if name == "" { name = strings.ToLower(method)+"_"+strings.Trim(path,"/"); name = strings.ReplaceAll(name,"/","_"); name = strings.ReplaceAll(name,"{",""); name = strings.ReplaceAll(name,"}","") }
			name = strings.NewReplacer(" ","_","-","_",".","_").Replace(name)
			desc := str(def["summary"])
			if d:=str(def["description"]); d!="" { if desc!="" { desc += " — " }; desc += d }
			params := make([]map[string]any,0)
			for _, p := range arr(def["parameters"]) { params=append(params,obj(p)) }
			bodySchema := map[string]any(nil)
			bodyRequired := false
			rb := obj(def["requestBody"])
			if len(rb)>0 {
				bodyRequired,_ = rb["required"].(bool)
				content := obj(rb["content"])
				media := obj(content["application/json"])
				if len(media)==0 { for _,v := range content { media=obj(v); break } }
				bodySchema=obj(media["schema"])
				if bodySchema==nil { bodySchema=map[string]any{"type":"object"} }
			}
			operations=append(operations,operation{name:name,method:strings.ToUpper(method),path:path,description:desc,parameters:params,bodySchema:bodySchema,bodyRequired:bodyRequired})
		}
	}
}
func toolDefinition(op operation) map[string]any {
	props:=map[string]any{}
	required:=[]string{}
	for _,p:=range op.parameters {
		name:=str(p["name"]); if name=="" { continue }
		schema:=obj(p["schema"]); if len(schema)==0 { schema=map[string]any{"type":"string"} }
		if d:=str(p["description"]); d!="" { schema=copyMap(schema); schema["description"]=d }
		props[name]=schema
		if p["required"]==true { required=append(required,name) }
	}
	if op.bodySchema!=nil { props["body"]=op.bodySchema; if op.bodyRequired { required=append(required,"body") } }
	input:=map[string]any{"type":"object","properties":props}
	if len(required)>0 { input["required"]=required }
	return map[string]any{"name":op.name,"description":op.description+" ["+op.method+" "+op.path+"]","inputSchema":input}
}
func copyMap(src map[string]any) map[string]any { dst:=map[string]any{}; for k,v:=range src { dst[k]=v }; return dst }
func mcpHandler(w http.ResponseWriter,r *http.Request) {
	if r.Method!="POST" { w.Header().Set("Allow","POST"); http.Error(w,"method not allowed",405); return }
	var req map[string]any
	if err:=json.NewDecoder(io.LimitReader(r.Body,4<<20)).Decode(&req); err!=nil { writeJSON(w,400,rpcError(nil,-32700,"Parse error")); return }
	id:=req["id"]
	switch str(req["method"]) {
	case "initialize":
		params:=obj(req["params"]); version:=str(params["protocolVersion"]); if version=="" { version="2025-03-26" }
		writeJSON(w,200,map[string]any{"jsonrpc":"2.0","id":id,"result":map[string]any{"protocolVersion":version,"capabilities":map[string]any{"tools":map[string]any{}},"serverInfo":map[string]any{"name":"acx-openapi-runtime","version":"0.3.0"}}})
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case "ping":
		writeJSON(w,200,map[string]any{"jsonrpc":"2.0","id":id,"result":map[string]any{}})
	case "tools/list":
		tools:=make([]any,0,len(operations)); for _,op:=range operations { tools=append(tools,toolDefinition(op)) }
		writeJSON(w,200,map[string]any{"jsonrpc":"2.0","id":id,"result":map[string]any{"tools":tools}})
	case "tools/call":
		params:=obj(req["params"]); name:=str(params["name"]); args:=obj(params["arguments"])
		for _,op:=range operations { if op.name==name { result,callErr:=execute(r.Context(),op,args,r.Header.Get("Authorization")); if callErr!=nil { writeJSON(w,200,map[string]any{"jsonrpc":"2.0","id":id,"result":map[string]any{"isError":true,"content":[]any{map[string]any{"type":"text","text":callErr.Error()}}}}); return }; writeJSON(w,200,map[string]any{"jsonrpc":"2.0","id":id,"result":map[string]any{"content":[]any{map[string]any{"type":"text","text":result}}}}); return } }
		writeJSON(w,200,rpcError(id,-32602,"Unknown tool: "+name))
	default:
		writeJSON(w,200,rpcError(id,-32601,"Method not found"))
	}
}
func rpcError(id any,code int,message string) map[string]any { return map[string]any{"jsonrpc":"2.0","id":id,"error":map[string]any{"code":code,"message":message}} }
func execute(ctx context.Context,op operation,args map[string]any,inboundAuthorization string)(string,error) {
	path:=op.path
	for _,p:=range op.parameters { if str(p["in"])=="path" { name:=str(p["name"]); value,ok:=args[name]; if !ok { return "",fmt.Errorf("missing path parameter %q",name) }; path=strings.ReplaceAll(path,"{"+name+"}",url.PathEscape(fmt.Sprint(value))) } }
	target:=strings.TrimRight(baseURL,"/")+"/"+strings.TrimLeft(path,"/")
	u,err:=url.Parse(target); if err!=nil { return "",err }
	q:=u.Query()
	headers:=http.Header{}
	for _,p:=range op.parameters {
		name,where:=str(p["name"]),str(p["in"]); value,ok:=args[name]; if !ok { continue }
		switch where { case "query": q.Set(name,fmt.Sprint(value)); case "header": headers.Set(name,fmt.Sprint(value)) }
	}
	u.RawQuery=q.Encode()
	var body io.Reader
	if value,ok:=args["body"]; ok { b,err:=json.Marshal(value); if err!=nil{return "",err}; body=bytes.NewReader(b); headers.Set("Content-Type","application/json") }
	req,err:=http.NewRequestWithContext(ctx,op.method,u.String(),body); if err!=nil{return "",err}
	for k,values:=range headers { for _,v:=range values { req.Header.Add(k,v) } }
	req.Header.Set("Accept","application/json")
	if forwardBearerTokenEnabled() && inboundBearerToken(inboundAuthorization)!="" { req.Header.Set("Authorization","Bearer "+inboundBearerToken(inboundAuthorization)) } else if token:=apiToken(); token!="" { req.Header.Set("Authorization","Bearer "+token) }
	if key:=os.Getenv("ACX_API_KEY"); key!="" { req.Header.Set("X-API-Key",key) }
	client:=&http.Client{Timeout:30*time.Second}
	resp,err:=client.Do(req); if err!=nil{return "",err}; defer resp.Body.Close()
	data,err:=io.ReadAll(io.LimitReader(resp.Body,2<<20)); if err!=nil{return "",err}
	result:=fmt.Sprintf("HTTP %d\n%s",resp.StatusCode,string(data))
	if resp.StatusCode>=400 { return result,fmt.Errorf("%s",result) }
	return result,nil
}
`
