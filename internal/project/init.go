package project

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var validName=regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func Init(name string)error{
	if !validName.MatchString(name)||name=="."||name==".." { return fmt.Errorf("invalid project name %q: use 1-64 letters, numbers, dots, underscores or hyphens",name) }
	root:=filepath.Clean(name)
	if _,err:=os.Stat(root);err==nil{return fmt.Errorf("directory already exists: %s",root)}else if !os.IsNotExist(err){return fmt.Errorf("check project directory: %w",err)}
	dirs:=[]string{"client/capabilities","client/adapters","client/protocols","server/identity","server/authorization","server/credentials","server/policies","assets"}
	for _,dir:=range dirs{if err:=os.MkdirAll(filepath.Join(root,dir),0755);err!=nil{_ = os.RemoveAll(root);return fmt.Errorf("create project directory: %w",err)}}
	manifest:=fmt.Sprintf("name = %q\nformat_version = 1\ndescription = \"ACX API application\"\n\n[client]\nenabled = true\n\n[server]\nenabled = true\n",name)
	if err:=os.WriteFile(filepath.Join(root,"acx.toml"),[]byte(manifest),0644);err!=nil{_ = os.RemoveAll(root);return fmt.Errorf("write manifest: %w",err)}
	moduleName:="acx.local/"+strings.ToLower(name)
	goMod:="module "+moduleName+"\n\ngo 1.23\n"
	if err:=os.WriteFile(filepath.Join(root,"go.mod"),[]byte(goMod),0644);err!=nil{_ = os.RemoveAll(root);return fmt.Errorf("write go.mod: %w",err)}
	entry:=`package main

import "fmt"

func main() {
	fmt.Println("Hello from ACX! Import an OpenAPI specification with: acx import openapi.yaml")
}
`
	if err:=os.WriteFile(filepath.Join(root,"client","capabilities","main.go"),[]byte(entry),0644);err!=nil{_ = os.RemoveAll(root);return fmt.Errorf("write capability entry point: %w",err)}
	fmt.Printf("Initialized ACX project: %s\n",name)
	return nil
}
