// Check local Markdown destinations without following external URLs.
const fs = require('node:fs')
const path = require('node:path')
const root = path.resolve(__dirname, '..')
function markdown(p){
 return fs.readdirSync(p,{withFileTypes:true}).flatMap(e=>{
  const file=path.join(p,e.name)
  return e.isDirectory()?markdown(file):e.name.endsWith('.md')?[file]:[]
 })
}
const files = [path.join(root,'README.md'),...markdown(path.join(root,'docs'))]
let bad=0,checked=0
for(const f of files){
 const body=fs.readFileSync(f,'utf8').replace(/```[\s\S]*?```/g,'')
 for(const m of body.matchAll(/\]\(([^)\s]+)\)/g)){
  const p=m[1].split(/[?#]/)[0]
  if(!p||/^([a-z]+:|\/)/i.test(p))continue
  const dest=path.resolve(path.dirname(f),decodeURIComponent(p))
  checked++
  if(!dest.startsWith(root+path.sep)||!fs.existsSync(dest)){
   bad++
   console.error(path.relative(root,f),p)
  }
 }
}
console.log({files:files.length,checked,bad})
if(bad)process.exitCode=1
