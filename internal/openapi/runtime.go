package openapi

// runtimeSource is embedded into imported projects. It intentionally uses only
// the Go standard library so the resulting .acx payload has no runtime module
// download requirement.
const runtimeSource = `package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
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
	mux.HandleFunc("/mcp", mcpHandler)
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
	props["headers"]=map[string]any{"type":"object","description":"Optional additional HTTP headers. Authorization and transport headers are managed by ACX.","additionalProperties":map[string]any{"type":"string"}}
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
		for _,op:=range operations { if op.name==name { started:=time.Now(); incomingAuthorization:=r.Header.Get("Authorization"); identity:=identityFromContext(r.Context()); subject,clientID,tokenID:="","",""; if identity!=nil { subject,clientID,tokenID=identity.Subject,identity.ClientID,identity.TokenID }; log.Printf("ACX tool call started: name=%s method=%s path=%s bearer=%t subject=%s client_id=%s token_id=%s",op.name,op.method,op.path,hasBearerHeader(incomingAuthorization),subject,clientID,tokenID); result,callErr:=execute(r.Context(),op,args); log.Printf("ACX tool call completed: name=%s duration=%s error=%t",op.name,time.Since(started),callErr!=nil); if callErr!=nil { writeJSON(w,200,map[string]any{"jsonrpc":"2.0","id":id,"result":map[string]any{"isError":true,"content":[]any{map[string]any{"type":"text","text":callErr.Error()}}}}); return }; writeJSON(w,200,map[string]any{"jsonrpc":"2.0","id":id,"result":map[string]any{"content":[]any{map[string]any{"type":"text","text":result}}}}); return } }
		writeJSON(w,200,rpcError(id,-32602,"Unknown tool: "+name))
	default:
		writeJSON(w,200,rpcError(id,-32601,"Method not found"))
	}
}
func rpcError(id any,code int,message string) map[string]any { return map[string]any{"jsonrpc":"2.0","id":id,"error":map[string]any{"code":code,"message":message}} }
func hasBearerHeader(value string) bool { return strings.HasPrefix(strings.ToLower(strings.TrimSpace(value)),"bearer ") }
func safeCustomHeader(name string) bool {
	key:=strings.ToLower(strings.TrimSpace(name))
	if key=="" || key=="authorization" || key=="proxy-authorization" || key=="cookie" || key=="set-cookie" || key=="host" || key=="content-length" || key=="connection" || key=="transfer-encoding" || key=="upgrade" || key=="dpop" { return false }
	for _, ch := range key {
		if !(ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-') { return false }
	}
	return !strings.HasPrefix(key,"proxy-") && !strings.HasPrefix(key,"sec-") && !strings.HasPrefix(key,"x-forwarded-") && !strings.HasPrefix(key,"x-internal-") && !strings.HasPrefix(key,"x-acx-")
}
func execute(ctx context.Context,op operation,args map[string]any)(string,error) {
	path:=op.path
	for _,p:=range op.parameters { if str(p["in"])=="path" { name:=str(p["name"]); value,ok:=args[name]; if !ok { return "",fmt.Errorf("missing path parameter %q",name) }; path=strings.ReplaceAll(path,"{"+name+"}",url.PathEscape(fmt.Sprint(value))) } }
	target:=strings.TrimRight(baseURL,"/")+"/"+strings.TrimLeft(path,"/")
	u,err:=url.Parse(target); if err!=nil { return "",err }
	q:=u.Query()
	headers:=http.Header{}
	for _,p:=range op.parameters {
		name,where:=str(p["name"]),str(p["in"]); value,ok:=args[name]; if !ok { continue }
		switch where { case "query": q.Set(name,fmt.Sprint(value)); case "header": if !safeCustomHeader(name) { return "",fmt.Errorf("header %q is managed by ACX and cannot be set through tool arguments",name) }; headers.Set(name,fmt.Sprint(value)) }
	}
	for name,value:=range obj(args["headers"]) {
		if !safeCustomHeader(name) { return "",fmt.Errorf("header %q cannot be set through tool arguments",name) }
		text,ok:=value.(string); if !ok { return "",fmt.Errorf("header %q must have a string value",name) }
		if strings.ContainsAny(text,"\r\n") { return "",fmt.Errorf("header %q contains invalid newline characters",name) }
		headers.Set(name,text)
	}
	u.RawQuery=q.Encode()
	var body io.Reader
	if value,ok:=args["body"]; ok { b,err:=json.Marshal(value); if err!=nil{return "",err}; body=bytes.NewReader(b); headers.Set("Content-Type","application/json") }
	req,err:=http.NewRequestWithContext(ctx,op.method,u.String(),body); if err!=nil{return "",err}
	for k,values:=range headers { for _,v:=range values { req.Header.Add(k,v) } }
	req.Header.Set("Accept","application/json")
	if token:=apiToken(); token!="" { req.Header.Set("Authorization","Bearer "+token) }
	if key:=apiKey(); key!="" { req.Header.Set("X-API-Key",key) }
	if identity:=identityFromContext(ctx); identity!=nil { if err:=ensureIdentityTransportSecure(u); err!=nil { return "",err }; if err:=applyIdentityAssertion(req,identity); err!=nil { return "",err } }
	client:=&http.Client{Timeout:30*time.Second}
	started:=time.Now()
	resp,err:=client.Do(req); if err!=nil{return "",err}; defer resp.Body.Close()
	log.Printf("ACX upstream response: method=%s path=%s status=%d duration=%s",op.method,op.path,resp.StatusCode,time.Since(started))
	data,err:=io.ReadAll(io.LimitReader(resp.Body,2<<20)); if err!=nil{return "",err}
	result:=fmt.Sprintf("HTTP %d\n%s",resp.StatusCode,string(data))
	if resp.StatusCode>=400 { return result,fmt.Errorf("%s",result) }
	return result,nil
}
`
