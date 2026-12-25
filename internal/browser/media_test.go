package browser

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

func TestPreviewSurfaceDensity(t *testing.T) {
	for _, w := range []int{1280, 1920, 2560} {
		h := w * 5 / 8
		if !surfaceMatches(w, h, 1280, 800) || surfaceMatches(w, h-86, 1280, 800) {
			t.Fatalf("unexpected surface match at %d × %d", w, h)
		}
	}
}

// A second animation outside a stable canvas changes Chromium's compositor
// damage rect. The tab must keep delivering frames across that transition.
func TestTabCaptureChangingDamage(t *testing.T) {
	if testing.Short() || installed() == "" || strings.Contains(installed(), "headless-shell") {
		t.Skip("requires full Chromium")
	}
	if runtime.GOOS == "windows" && os.Getenv("CI") == "true" {
		t.Skip("Windows CI uses the software compositor")
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><style>body{margin:0}canvas,div{position:absolute;will-change:transform}
canvas{top:180px}div{top:10px;width:100px;height:100px}</style>
<div></div><canvas width="800" height="400"></canvas><script>
const ctx=document.querySelector('canvas').getContext('2d'), other=document.querySelector('div')
let until=0
requestAnimationFrame(function draw(t){
  ctx.fillStyle='hsl('+Math.floor(t/3)+' 80% 50%)'
  ctx.fillRect(0,0,800,400)
  other.style.background=t<until ? ctx.fillStyle : 'transparent'
  requestAnimationFrame(draw)
})
</script>`)
	}))
	defer site.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	pages := New(ctx, t.TempDir(), nil)
	defer pages.Close(context.Background())
	const id = "project/damage"
	if _, err := pages.Do(ctx, id, Action{Name: "open", URL: site.URL, Width: 800, Height: 600}); err != nil {
		t.Fatal(err)
	}
	state, err := pages.State(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	watch, stop := context.WithCancel(ctx)
	defer stop()
	acks := make(chan uint32, 8)
	frames := make(chan time.Time, 256)
	var seq uint32
	packet := func(kind byte, _ []byte) bool {
		if kind != 'v' {
			return true
		}
		// The reliable stream numbers video payloads consecutively from 1.
		seq++
		select {
		case acks <- seq:
		case <-watch.Done():
			return false
		}
		select {
		case frames <- time.Now():
			return true
		case <-watch.Done():
			return false
		}
	}
	_, err = pages.StartDirect(watch, id, state.Agent, true, DirectMedia{
		FPS: 120, Reliable: true, Acks: acks, Stop: stop, Packet: packet,
	})
	if err != nil {
		t.Fatal(err)
	}
	next := func() time.Time {
		select {
		case stamp := <-frames:
			return stamp
		case <-watch.Done():
			t.Fatal("capture stopped")
			return time.Time{}
		}
	}
	var stalls int
	for range 2 {
		// Allow the animation sampler's two-second history to expire.
		start := next()
		last := start
		for last.Sub(start) < 2200*time.Millisecond {
			last = next()
		}
		change := last
		_, err = pages.Do(ctx, id, Action{Name: "evaluate", Script: "until=performance.now()+650"})
		if err != nil {
			t.Fatal(err)
		}
		var gap time.Duration
		for last.Sub(change) < 500*time.Millisecond {
			now := next()
			gap = max(gap, now.Sub(last))
			last = now
		}
		t.Logf("largest gap on animation change: %s", gap)
		if gap > 200*time.Millisecond {
			stalls++
		}
	}
	if stalls == 2 {
		t.Fatal("repeated capture stalls on changing damage bounds")
	}
}

// Exercise the real encoder, audio mix, responsive surface and track teardown.
// No external server, camera, microphone, desktop or speaker is used.
func TestTabMediaAndEmulation(t *testing.T) {
	if testing.Short() || installed() == "" || strings.Contains(installed(), "headless-shell") {
		t.Skip("requires full Chromium")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1">
  <style>button{position:fixed;right:0;bottom:0;width:100px;height:100px}</style>
  <button ontouchstart="document.title='Touched'">Press</button>
  <script>onclick=()=>{window.audio=new AudioContext();const tone=audio.createOscillator();tone.connect(audio.destination);tone.start()}</script>`)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	const id = "project/test"
	pages := New(ctx, t.TempDir(), nil)
	defer pages.Close(context.Background())
	if _, err := pages.Do(ctx, id, Action{Name: "open", URL: server.URL, Width: 800, Height: 600}); err != nil {
		t.Fatal(err)
	}
	state, _ := pages.State(ctx, id)
	first := state.Agent
	user := func(a UserAction) Result {
		t.Helper()
		a.TabID = first
		r, err := pages.User(ctx, id, a)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	user(UserAction{Name: "viewport", Width: 390, Height: 844, Mobile: true, Touch: true})
	if _, err := pages.User(ctx, id, UserAction{Name: "viewport", TabID: first, Width: -1, Height: 1280}); err == nil {
		t.Fatal("invalid viewport accepted")
	}
	if _, err := pages.Do(ctx, id, Action{Name: "new", URL: server.URL, Width: 900, Height: 600}); err != nil {
		t.Fatal(err)
	}
	state, _ = pages.State(ctx, id)
	if len(state.Tabs) != 2 || !state.Tabs[0].Touch || !state.Tabs[0].Mobile || state.Tabs[1].Touch || state.Tabs[1].Width != 900 {
		t.Fatal(state)
	}
	var receiver context.Context
	if err := pages.use(ctx, id, false, false, func(_ context.Context, s *session) error { receiver = s.find(state.Agent).ctx; return nil }); err != nil {
		t.Fatal(err)
	}
	evaluate := func(script string) string {
		t.Helper()
		call, end := context.WithTimeout(receiver, 10*time.Second)
		defer end()
		result, err := chromedp.Run(call, chromedp.Evaluate[string](script, chromedp.EvalAwaitPromise))
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	// Apply real worker PNGs to an independent canvas and check every pixel.
	// A discarded candidate must not become the reference for the next still.
	if r := evaluate(`(async()=>{
 let request, response
 const self={addEventListener(_,fn){request=fn},postMessage(msg){response=msg}}
 ` + atlasWorker + `
 const w=518,h=334
 const input=new OffscreenCanvas(w,h), output=new OffscreenCanvas(w,h)
 const ctx=input.getContext('2d'), dst=output.getContext('2d')
 ctx.fillStyle='#172435'
 ctx.fillRect(0,0,w,h)
 async function step(base,commit=true){
   const image=new VideoFrame(input,{timestamp:1})
   await request({data:{image,base}})
   const {rects,bytes}=response
   if(commit && rects.length){
     const png=await createImageBitmap(new Blob([bytes],{type:'image/png'}))
     if(png.width*png.height>w*h||rects.length>96)throw Error('oversize')
     for(const [x,y,r,s,u,v] of rects)dst.drawImage(png,u,v,r,s,x,y,r,s)
     png.close()
   }
   await request({data:{commit}})
   if(commit){
     const a=ctx.getImageData(0,0,w,h).data,b=dst.getImageData(0,0,w,h).data
     if(!a.every((v,i)=>v===b[i]))throw Error('pixel mismatch')
   }
   return rects.reduce((sum,r)=>sum+r[2]*r[3],0)
 }
 if(await step(0)!==w*h)return 'initial'
 ctx.fillStyle='#fff'
 ctx.fillRect(0,0,1,1)
 ctx.fillRect(w-1,0,1,1)
 if(await step(1)!==2)return 'distant'
 ctx.fillRect(17,85,1,1)
 await step(2,false)
 ctx.fillRect(47,88,1,1)
 await step(2)
 if(await step(3)!==0||response.bytes.byteLength!==1)return 'no-op'
 for(let y=0;y<h;y+=33)for(let x=0;x<w;x+=64)ctx.fillRect(x,y,1,1)
 ctx.fillRect(w-1,h-1,1,1)
 await step(4)
 return 'ok'
 })()`); r != "ok" {
		t.Fatalf("unexpected lossless atlas: %s", r)
	}
	// All updates, including the first frame and sparse small changes, use
	// the same video reference. A still must not break the delta chain.
	if r := evaluate(`(async()=>{
 let controller, now=0
 const performance={now:()=>now}, sent=[]
 class MediaStreamTrackProcessor {
   readable=new ReadableStream({start(c){controller=c}})
 }
 class VideoEncoder {
   constructor(callbacks){this.callbacks=callbacks}
   configure(){}
   encode(frame,{keyFrame}){
     this.callbacks.output({type:keyFrame?'key':'delta',byteLength:1,copyTo(){}})
   }
   close(){}
 }
 const channel=Object.assign(new EventTarget(),{
   send(data){
     if(typeof data!=='string')return
     const msg=JSON.parse(data)
     if(msg.kind==='png' && msg.rects.join()!=='0,0,96,96,0,0')throw Error('partial PNG')
     sent.push(msg.kind+(msg.independent?'!':''))
     // Delay the first WebSocket ACK past the QUIC retry deadline.
     if(msg.seq!==1) queueMicrotask(()=>channel.dispatchEvent(new MessageEvent('message',{data:String(msg.seq)})))
   },close(){}
 })
 const video={async applyConstraints(){}}
 // A static tab may deliver just one valid 1.5x frame during warmup,
 // even though the local capture requested up to 2x.
 const done=(` + hybrid + `)({channel,video,width:64,height:64,captureSize:{width:{max:128}}},true)
 await Promise.resolve()
 const c=new OffscreenCanvas(96,96)
 async function feed(t){
   now=t
   const n=sent.length
   c.getContext('2d').fillRect(t%63,0,1,1)
   controller.enqueue(new VideoFrame(c,{timestamp:t*1000}))
   for(let i=0;i<100&&sent.length===n;i++)await new Promise(r=>setTimeout(r,5))
 }
 await feed(0)
 if(sent.length!==1)return 'no tab video during warmup'
 await new Promise(r=>setTimeout(r,810))
 channel.dispatchEvent(new MessageEvent('message',{data:'1'}))
 await feed(810)
 await feed(1400)
 await new Promise(r=>setTimeout(r,1200))
 await feed(3100)
 controller.close()
 await done
 return sent.join()
 })()`); r != "key!,delta,delta,png,delta" {
		t.Fatalf("unexpected sparse video stream: %s", r)
	}
	// A confirmed still permits small video regions, even for chroma-only
	// edits on a surface whose chroma stride is not word aligned. Partial
	// keys must not start a QUIC group. A return to motion requires a key.
	if r := evaluate(`(async()=>{
 let controller, now=0, regionWarmed=false
 const performance={now:()=>now}, sent=[], width=518, height=334
 const fetch=async url=>{
   if(url!=='difference.wasm')throw Error(url)
   return new Response(Uint8Array.from(atob("` + base64.StdEncoding.EncodeToString([]byte(differenceWasm)) + `"),c=>c.charCodeAt(0)))
 }
 const configs=[]
 class MediaStreamTrackProcessor {
   readable=new ReadableStream({start(c){controller=c}})
 }
 class VideoEncoder {
   constructor(callbacks){this.callbacks=callbacks}
   configure(config){
     configs.push([config.width,config.height,config.bitrateMode].join('/'))
     this.cfg=config
   }
   encode(frame,{keyFrame}){
     if(frame.displayWidth!==this.cfg.width || frame.displayHeight!==this.cfg.height)
       throw Error('wrong crop size')
     this.callbacks.output({type:keyFrame?'key':'delta',byteLength:1,copyTo(){}})
     if(this.cfg.width!==width)regionWarmed=true
   }
   close(){}
 }
 const channel=Object.assign(new EventTarget(),{
   send(data){
     if(typeof data!=='string')return
     const m=JSON.parse(data)
     sent.push(m.kind==='png'?'png':m.codec+':'+m.kind+(m.independent?'!':':'+m.box.join('/')))
     queueMicrotask(()=>channel.dispatchEvent(new MessageEvent('message',{data:String(m.seq)})))
   },close(){}
 })
 const video={async applyConstraints(){}}
 const done=(` + hybrid + `)({channel,video,width,height,captureSize:{width:{max:width}},codecs:['av1']},false,true)
 await Promise.resolve()
 const raw=new Uint8Array(width*height*1.5).fill(128)
 async function feed(t) {
   now=t
   const n=sent.length
   controller.enqueue(new VideoFrame(raw,{format:'I420',codedWidth:width,codedHeight:height,timestamp:t*1000}))
   for(let i=0;i<100&&sent.length===n;i++)await new Promise(r=>setTimeout(r,5))
 }
 await feed(0)
 // The still and the regional encoder probe run in parallel. A frame
 // arriving before both finish legitimately stays on the full video stream.
 for(let i=0;i<200&&(sent.length<2||!regionWarmed);i++)await new Promise(r=>setTimeout(r,10))
 if(sent.length<2||!regionWarmed)return 'still or regional encoder not ready: '+configs.join()+' '+sent.join()
 raw[raw.length-1]=64
 await feed(1400)
 raw[raw.length-1]=72
 await feed(1580)
 raw[0]=31
 await feed(1730)
 raw[140]=77
 await feed(1735)
 raw[0]=62
 raw[width*height-1]=42
 await feed(1740)
 await feed(1750)
 controller.close()
 await done
 return configs.join()+' '+sent.join()
 })()`); r != "518/334/,128/128/quantizer av1:key!,png,av1:key:390/206/128/128,av1:delta:390/206/128/128,av1:delta:0/0/128/128,av1:delta:128/0/128/128,av1:key!,av1:delta:0/0/518/334" {
		t.Fatalf("unexpected regional stream: %s", r)
	}
	// Force a software AV1 start, then drop the first hardware key. Its retry
	// must be an independent keyframe even if the source is now still.
	if r := evaluate(`(async()=>{
 let controller, ready
 const performance={now:()=>0}, sent=[]
 class MediaStreamTrackProcessor {
   readable=new ReadableStream({start(c){controller=c}})
 }
 class VideoEncoder {
   constructor(callbacks){this.callbacks=callbacks}
   configure(config){this.av1=config.codec.startsWith('av01')}
   encode(frame,{keyFrame}){
     const emit=()=>this.callbacks.output({type:keyFrame?'key':'delta',byteLength:1,copyTo(){}})
     if(this.av1&&!ready)ready=emit
     else emit()
   }
   close(){}
 }
 const ack=n=>channel.dispatchEvent(new MessageEvent('message',{data:String(n)}))
 const channel=Object.assign(new EventTarget(),{
   send(data){
     if(typeof data!=='string')return
     const msg=JSON.parse(data)
     sent.push(msg.codec+':'+msg.kind)
     if(msg.seq!==3)queueMicrotask(()=>ack(msg.seq))
   },close(){}
 })
 const video={async applyConstraints(){}}
 const done=(` + hybrid + `)({channel,video,width:64,height:64,captureSize:{width:{max:64}},codecs:['av1']})
 await Promise.resolve()
 const c=new OffscreenCanvas(64,64)
 c.getContext('2d').fillRect(0,0,64,64)
 async function feed(n){
   controller.enqueue(new VideoFrame(c,{timestamp:n*10000}))
   for(let i=0;i<100&&sent.length<n;i++)await new Promise(r=>setTimeout(r,5))
 }
 await feed(1)
 await feed(2)
 ready()
 await new Promise(r=>setTimeout(r,0))
 await feed(3)
 for(let i=0;i<120&&sent.length<4;i++)await new Promise(r=>setTimeout(r,10))
 controller.close()
 await done
 return sent.join()
 })()`); r != "av1:key,av1:delta,av1:key,av1:key" {
		t.Fatalf("unexpected video bootstrap or QUIC recovery: %s", r)
	}
	// Reject hardware AV1 before its first output. Even with HEVC and VP8
	// advertised, software AV1 must be tried before changing the format.
	if r := evaluate(`(async()=>{
 let controller
 const attempts=[],sent=[]
 class MediaStreamTrackProcessor {
   readable=new ReadableStream({start(c){controller=c}})
 }
 class VideoEncoder {
   constructor(callbacks){this.callbacks=callbacks}
   configure(config){
     attempts.push(config.hardwareAcceleration)
     this.hw=config.hardwareAcceleration==='prefer-hardware'
   }
   encode(frame,{keyFrame}){
     if(this.hw)this.callbacks.error()
     else this.callbacks.output({type:keyFrame?'key':'delta',byteLength:1,copyTo(){}})
   }
   close(){}
 }
 const channel=Object.assign(new EventTarget(),{
   send(data){
     if(typeof data!=='string')return
     const msg=JSON.parse(data)
     sent.push(msg.codec+':'+msg.kind)
     queueMicrotask(()=>channel.dispatchEvent(new MessageEvent('message',{data:String(msg.seq)})))
   },close(){}
 })
 const video={async applyConstraints(){}}
 const done=(` + hybrid + `)({channel,video,width:64,height:64,captureSize:{width:{max:64}},codecs:['av1','hevc','vp8']})
 await Promise.resolve()
 const c=new OffscreenCanvas(64,64)
 c.getContext('2d').fillRect(0,0,64,64)
 for(let i=0;i<2;i++){
   controller.enqueue(new VideoFrame(c,{timestamp:i*10000}))
   for(let j=0;j<100&&sent.length<=i;j++)await new Promise(r=>setTimeout(r,5))
 }
 controller.close()
 await done
 return attempts.join()+' '+sent.join()
 })()`); r != "prefer-hardware,prefer-software av1:key,av1:delta" {
		t.Fatalf("unexpected software AV1 fallback: %s", r)
	}
	// A PNG still being encoded must not block or overwrite newer video.
	if r := evaluate(`(async()=>{
 let controller, finish
 const sent=[]
 class MediaStreamTrackProcessor {
   readable=new ReadableStream({start(c){controller=c}})
 }
 class VideoEncoder {
   constructor(callbacks){this.callbacks=callbacks}
   configure(){}
   encode(frame,{keyFrame}){
     this.callbacks.output({type:keyFrame?'key':'delta',byteLength:1,copyTo(){}})
   }
   close(){}
 }
 const channel=Object.assign(new EventTarget(),{
   send(data){
     if(typeof data!=='string')return
     const msg=JSON.parse(data)
     sent.push(msg.kind)
     queueMicrotask(()=>channel.dispatchEvent(new MessageEvent('message',{data:String(msg.seq)})))
   },close(){}
 })
 const c=new window.OffscreenCanvas(64,64)
 c.getContext('2d').fillRect(0,0,5,5)
 class OffscreenCanvas {
   getContext(){return {drawImage(){}}}
   convertToBlob(){return new Promise(r=>{finish=()=>r(new Blob(['still']))})}
 }
 const video={async applyConstraints(){}}
 const done=(` + hybrid + `)({channel,video,width:64,height:64,captureSize:{width:{max:64}}})
 await Promise.resolve()
 controller.enqueue(new VideoFrame(c,{timestamp:0}))
 for(let i=0;i<200&&!finish;i++)await new Promise(r=>setTimeout(r,10))
 controller.enqueue(new VideoFrame(c,{timestamp:2000000}))
 for(let i=0;i<50&&sent.length<2;i++)await new Promise(r=>setTimeout(r,5))
 finish()
 await new Promise(r=>setTimeout(r,10))
 controller.close()
 await done
 return sent.join()
 })()`); r != "key,delta" {
		t.Fatalf("obsolete still frame: %s", r)
	}
	// Inject one unavailable hardware session. A subsequent resize must not
	// bypass backoff, and an idle encoder must recover without reloading.
	if r := evaluate(`(async()=>{
 const attempts=[], sent=[]
 let now=0, controller
 const performance={now:()=>now}
 class VideoEncoder {
   constructor(callbacks){this.callbacks=callbacks}
   configure(config){attempts.push(config.hardwareAcceleration)}
   encode(){
     if(attempts.length===1) this.callbacks.error()
     else this.callbacks.output({type:'key',byteLength:1,copyTo(){}})
   }
   close(){}
 }
 class MediaStreamTrackProcessor {
   readable=new ReadableStream({start(c){controller=c}})
 }
 const channel=Object.assign(new EventTarget(),{
   send(data){
     if(typeof data!=='string')return
     const msg=JSON.parse(data)
     sent.push(msg.kind)
     queueMicrotask(()=>channel.dispatchEvent(new MessageEvent('message',{data:String(msg.seq)})))
   },
   close(){}
 })
 const video={async applyConstraints(){}}
 const done=(` + hybrid + `)({channel,video,width:64,height:64,captureSize:{width:{max:64}}})
 await Promise.resolve()
 async function feed(size,n){
   const surface=new OffscreenCanvas(size,size)
   surface.getContext('2d').fillRect(0,0,size,size)
   controller.enqueue(new VideoFrame(surface,{timestamp:now}))
   for(let i=0;i<100&&sent.length<n;i++)await new Promise(r=>setTimeout(r,5))
 }
 await feed(64,1)
 await feed(32,1)
 await feed(64,2)
 await feed(96,3)
 await feed(96,4)
 now=6500
 await feed(64,5)
 await feed(64,6)
 controller.close()
 await done
 return attempts.join()+':'+sent.join()
 })()`); r != "prefer-hardware,prefer-software,prefer-software,prefer-hardware:key,key,key,key,key,key" {
		t.Fatalf("unexpected encoder handoff: %s", r)
	}
	watch, release := context.WithCancel(ctx)
	defer release()
	video, audio := make(chan bool, 1), make(chan bool, 1)
	resized := make(chan bool, 1)
	acks := make(chan uint32, 8)
	var seq uint32
	var landscape bool
	_, err := pages.StartDirect(watch, id, first, true, DirectMedia{Codecs: []string{"avc"}, Acks: acks, Stop: release, Packet: func(kind byte, data []byte) bool {
		switch kind {
		case 'h':
			var h struct {
				Seq         uint32
				Surface     MediaSurface
				Independent bool
			}
			if json.Unmarshal(data, &h) != nil {
				return false
			}
			seq = h.Seq
			landscape = h.Independent && h.Surface.Width == 844 && h.Surface.Height == 392
		case 'v':
			if landscape {
				select {
				case resized <- true:
				default:
				}
			}
			select {
			case video <- true:
			default:
			}
			select {
			case acks <- seq:
			case <-watch.Done():
				return false
			}
		case 'a':
			if len(data) > 32 {
				select {
				case audio <- true:
				default:
				}
			}
		}
		return true
	}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-video:
	case <-time.After(5 * time.Second):
		t.Fatal("no tab video")
	}
	user(UserAction{Name: "touchStart", X: 370, Y: 815})
	user(UserAction{Name: "touchEnd"})
	shot := user(UserAction{Name: "capture", X: 370, Y: 815})
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(shot.Data))
	if err != nil || cfg.Width != 390 || cfg.Height != 844 || !strings.Contains(shot.Text, `"tag":"button"`) {
		t.Fatal(cfg, err, shot.Text)
	}
	select {
	case <-audio:
	case <-time.After(5 * time.Second):
		t.Fatal("no tab audio")
	}
	user(UserAction{Name: "viewport", Width: 844, Height: 390, Mobile: true})
	select {
	case <-resized:
	case <-watch.Done():
		t.Fatal("capture closed during orientation change")
	case <-time.After(5 * time.Second):
		t.Fatal("no independent landscape frame")
	}
	select {
	case <-audio:
	default:
	}
	select {
	case <-audio:
	case <-time.After(3 * time.Second):
		t.Fatal("no audio after orientation change")
	}
	release()
	for i := 0; i < 60; i++ {
		state, _ = pages.State(ctx, id)
		if !state.Tabs[0].Viewed && state.Tabs[0].Title == "Touched" {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if state.Tabs[0].Viewed || state.Tabs[0].Title != "Touched" {
		t.Fatal(state)
	}
	r, err := pages.Do(ctx, id, Action{Name: "evaluate", TabID: first, Script: "[innerWidth,innerHeight,navigator.maxTouchPoints,screen.orientation.type]"})
	if err != nil || !strings.Contains(r.Text, `[844,390,0,"landscape-primary"]`) {
		t.Fatal(r.Text, err)
	}
}
