// Optional browser smoke test: Node 22+, Edge/Chrome, no npm dependencies.
// node scripts/smoke_panel.mjs path/to/xfrpc [path/to/browser]
import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import net from 'node:net';
import {spawn, spawnSync} from 'node:child_process';
import {once} from 'node:events';

const binary=path.resolve(process.argv[2]||'dist/xfrpc.exe');
const browser=process.argv[3]||(process.platform==='win32'?'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe':'google-chrome');
const root=await fs.mkdtemp(path.join(os.tmpdir(),'xfrpc-ui-'));
const configDir=path.join(root,'config');
const children=[];
let ws;
const delay=ms=>new Promise(r=>setTimeout(r,ms));
async function freePort(){const s=net.createServer();s.listen(0,'127.0.0.1');await once(s,'listening');const p=s.address().port;await new Promise(r=>s.close(r));return p}
async function until(fn){const deadline=Date.now()+15000;let last;while(Date.now()<deadline){try{const v=await fn();if(v)return v}catch(e){last=e}await delay(100)}throw last||Error('UI condition timed out')}
function start(command,args){const c=spawn(command,args,{windowsHide:true,stdio:'ignore'});children.push(c);return c}
try{
 const init=spawnSync(binary,['init','-dir',configDir,'-host','127.0.0.1'],{windowsHide:true});if(init.status!==0)throw Error('init failed');
 const cfg=JSON.parse(await fs.readFile(path.join(configDir,'server.json'),'utf8'));
 const [native,web,bridge,debug,mapped]=await Promise.all(Array.from({length:5},freePort));
 Object.assign(cfg,{listen:`127.0.0.1:${native}`,web:`127.0.0.1:${web}`,bridge_listen:`127.0.0.1:${bridge}`,rules:[]});
 await fs.writeFile(path.join(configDir,'server.json'),JSON.stringify(cfg));
 start(binary,['server','-config',path.join(configDir,'server.json')]);
 start(browser,['--headless=new','--disable-gpu','--no-first-run','--no-default-browser-check','--ignore-certificate-errors',`--remote-debugging-port=${debug}`,`--user-data-dir=${path.join(root,'browser')}`,'about:blank']);
 const page=await until(async()=>{const pages=await(await fetch(`http://127.0.0.1:${debug}/json/list`)).json();return pages.find(p=>p.type==='page')});
 ws=new WebSocket(page.webSocketDebuggerUrl);await once(ws,'open');
 let seq=0;const pending=new Map();
 ws.addEventListener('message',e=>{const m=JSON.parse(e.data);if(m.id&&pending.has(m.id)){const p=pending.get(m.id);pending.delete(m.id);m.error?p.reject(Error(m.error.message)):p.resolve(m.result)}});
 function rpc(method,params={}){return new Promise((resolve,reject)=>{const id=++seq;pending.set(id,{resolve,reject});ws.send(JSON.stringify({id,method,params}))})}
 async function evaluate(expression){const r=await rpc('Runtime.evaluate',{expression,awaitPromise:true,returnByValue:true});if(r.exceptionDetails)throw Error(r.exceptionDetails.text);return r.result.value}
 await rpc('Page.navigate',{url:`https://127.0.0.1:${web}`});
 await until(()=>evaluate("document.getElementById('token')!==null"));
 await evaluate(`document.getElementById('token').value=${JSON.stringify(cfg.admin_token)};document.getElementById('loginForm').requestSubmit()`);
 await until(()=>evaluate("!document.getElementById('main').hidden"));
 await evaluate("document.getElementById('clientID').value='browser-test';document.getElementById('clientForm').requestSubmit()");
 await until(()=>evaluate("!document.getElementById('secret').hidden&&document.getElementById('command').value.includes('xfrp1.')"));
 await evaluate(`document.getElementById('hideSecret').click();document.getElementById('ruleName').value='browser-rule';document.getElementById('ruleClient').value='browser-test';document.getElementById('ruleListen').value='127.0.0.1:${mapped}';document.getElementById('ruleTarget').value='127.0.0.1:3389';document.getElementById('ruleForm').requestSubmit()`);
 await until(()=>evaluate("document.getElementById('rules').textContent.includes('127.0.0.1:3389')"));
 await evaluate("document.querySelector('#rules button').click();document.getElementById('ruleTarget').value='192.168.1.5:22';document.getElementById('ruleForm').requestSubmit()");
 await until(()=>evaluate("document.getElementById('rules').textContent.includes('192.168.1.5:22')"));
 const disk=JSON.parse(await fs.readFile(path.join(configDir,'server.json'),'utf8'));if(disk.rules[0].target!=='192.168.1.5:22')throw Error('UI change not persisted');
 await rpc('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:true});
 if(await evaluate('document.documentElement.scrollWidth>window.innerWidth'))throw Error('mobile layout overflows');
 await fs.mkdir('.cache',{recursive:true});const screenshot=await rpc('Page.captureScreenshot',{format:'png',captureBeyondViewport:false});await fs.writeFile('.cache/panel-mobile.png',Buffer.from(screenshot.data,'base64'));
 console.log('PASS: browser login, client enrollment, rule create/edit/persistence, mobile layout');
}finally{
 ws?.close();
 for(const child of children.reverse()){
  if(process.platform==='win32')spawnSync('taskkill',['/PID',String(child.pid),'/T','/F'],{windowsHide:true,stdio:'ignore'});else child.kill('SIGTERM');
 }
 // Only delete the explicitly created, resolved temporary test directory.
 if(path.dirname(path.resolve(root))===path.resolve(os.tmpdir())&&path.basename(root).startsWith('xfrpc-ui-'))await fs.rm(root,{recursive:true,force:true,maxRetries:10,retryDelay:200});
}
