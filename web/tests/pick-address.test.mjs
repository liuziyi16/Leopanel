import { pickAddress, borrowCardAddresses, hostPortKey, classifyAddress, addressKindLabel, splitLanOther, selectAllState, deriveTailscaleUrl } from '../src/utils.ts'
let fail=0
const eq=(name,got,want)=>{ if(got!==want){fail++;console.log('FAIL',name,got,'!=',want)} else console.log('ok',name) }
const A={lan:'http://192.168.1.10:8080',wan:'https://qb.example.com',custom:'http://100.68.2.33:8080'}
// 内/外手动 × 三地址
eq('manual lan',pickAddress(A,'lan',{manual:true,tailscaleClient:false}),A.lan)
eq('manual wan',pickAddress(A,'wan',{manual:true,tailscaleClient:false}),A.wan)
eq('manual lan + ts client strict',pickAddress(A,'lan',{manual:true,tailscaleClient:true}),A.lan)
eq('manual wan + ts client strict',pickAddress(A,'wan',{manual:true,tailscaleClient:true}),A.wan)
// 自动 LAN/WAN 判定（非 TS 源）
eq('auto lan',pickAddress(A,'lan',{manual:false,tailscaleClient:false}),A.lan)
eq('auto wan',pickAddress(A,'wan',{manual:false,tailscaleClient:false}),A.wan)
// 自动 + TS 源：优先 TS 地址（custom），无论判定 lan/wan
eq('auto ts judged wan',pickAddress(A,'wan',{manual:false,tailscaleClient:true}),A.custom)
eq('auto ts judged lan',pickAddress(A,'lan',{manual:false,tailscaleClient:true}),A.custom)
// TS 地址填在 wan 字段也优先；ts.net 域名
eq('ts in wan field',pickAddress({lan:A.lan,wan:'http://100.68.2.33:8080'},'wan',{manual:false,tailscaleClient:true}),'http://100.68.2.33:8080')
eq('ts.net custom',pickAddress({lan:A.lan,wan:A.wan,custom:'https://nas.tail1234.ts.net:8080'},'wan',{manual:false,tailscaleClient:true}),'https://nas.tail1234.ts.net:8080')
// 无 TS 地址时自动+TS 源回落判定侧
eq('auto ts no ts addr',pickAddress({lan:A.lan,wan:A.wan},'wan',{manual:false,tailscaleClient:true}),A.wan)
// 只有内网（旧服务配置）：外网模式回落内网，不假装不可达
eq('only lan, wan mode',pickAddress({lan:A.lan},'wan',{manual:true,tailscaleClient:false}),A.lan)
eq('only wan, lan mode',pickAddress({wan:A.wan},'lan',{manual:true,tailscaleClient:false}),A.wan)
eq('only custom',pickAddress({custom:A.custom},'wan',{manual:true,tailscaleClient:false}),A.custom)
eq('empty',pickAddress({},'lan',{manual:false,tailscaleClient:false}),'')
// 借地址：同 host:port 命中、默认端口归一、不命中
const cards=[{lanUrl:'http://192.168.1.10:8080',wanUrl:'https://qb.example.com',customUrl:'http://100.68.2.33:8080'},
             {lanUrl:'http://192.168.1.10:8096',wanUrl:'https://emby.example.com',customUrl:''}]
eq('borrow hit wan',borrowCardAddresses('http://192.168.1.10:8080',cards).others[0],'https://qb.example.com')
eq('borrow hit custom',borrowCardAddresses('192.168.1.10:8080',cards).others[1],'http://100.68.2.33:8080')
eq('borrow miss',borrowCardAddresses('http://192.168.1.10:8123',cards).others.length,0)
eq('hostport default https',hostPortKey('https://qb.example.com'),'qb.example.com:443')
eq('hostport default http',hostPortKey('http://192.168.1.10'),'192.168.1.10:80')

// 分类矩阵
eq('classify 192.168',classifyAddress('http://192.168.1.10:8080'),'lan')
eq('classify 10',classifyAddress('http://10.0.0.5'),'lan')
eq('classify 172.16',classifyAddress('http://172.31.0.5'),'lan')
eq('classify 172.32 public',classifyAddress('http://172.32.0.5'),'wan')
eq('classify localhost',classifyAddress('http://localhost:3000'),'lan')
eq('classify nas.local',classifyAddress('http://nas.local:5000'),'lan')
eq('classify ts ip',classifyAddress('http://100.68.2.33:8080'),'tailscale')
eq('classify 100.128 public',classifyAddress('http://100.128.0.1'),'wan')
eq('classify ts.net',classifyAddress('https://nas.tail1234.ts.net'),'tailscale')
eq('classify domain',classifyAddress('https://qb.example.com'),'wan')
eq('classify public ip',classifyAddress('http://8.8.8.8:8080'),'wan')
eq('classify empty',classifyAddress(''),'')
eq('label lan',addressKindLabel('192.168.1.10:8080'),'局域网')
eq('label ts',addressKindLabel('http://100.68.2.33'),'Tailscale')
eq('label wan',addressKindLabel('https://example.com'),'外网')
// 按值选址：填错字段也纠正（lan 字段放域名、wan 字段放局域网）
const M={lan:'https://qb.example.com',wan:'http://192.168.1.10:8080'}
eq('misplaced lan mode',pickAddress(M,'lan',{manual:true,tailscaleClient:false}),M.wan)
eq('misplaced wan mode',pickAddress(M,'wan',{manual:true,tailscaleClient:false}),M.lan)
// 只有 Tailscale 其他地址：外网模式用它
eq('only ts wan mode',pickAddress({lan:A.lan,wan:A.custom},'wan',{manual:true,tailscaleClient:false}),A.custom)
// splitLanOther 无损：双其他保留、错位纠正、单地址
eq('split both other',JSON.stringify(splitLanOther(A)),JSON.stringify({lan:A.lan,others:[A.wan,A.custom]}))
eq('split misplaced',JSON.stringify(splitLanOther(M)),JSON.stringify({lan:M.wan,others:[M.lan]}))
eq('split only other',JSON.stringify(splitLanOther({wan:A.wan})),JSON.stringify({lan:'',others:[A.wan]}))
eq('split empty',JSON.stringify(splitLanOther({})),JSON.stringify({lan:'',others:[]}))
// N 个其他地址：同类按用户顺序、外网域名优先于 Tailscale、自动+TS 优先首个 TS
const N={lan:A.lan,others:['http://100.68.2.33:8080','https://b.example.com','https://a.example.com','http://100.70.0.5:8080']}
eq('N wan mode domain first in order',pickAddress(N,'wan',{manual:true,tailscaleClient:false}),'https://b.example.com')
eq('N auto ts first ts in order',pickAddress(N,'wan',{manual:false,tailscaleClient:true}),'http://100.68.2.33:8080')
eq('N lan mode',pickAddress(N,'lan',{manual:true,tailscaleClient:false}),A.lan)
eq('N split keeps all',JSON.stringify(splitLanOther(N).others),JSON.stringify(N.others))
eq('N borrow all',JSON.stringify(borrowCardAddresses(A.lan,[{lanUrl:A.lan,wanUrl:'',customUrl:'',otherUrls:N.others}]).others),JSON.stringify(N.others))
eq('N dedupe',JSON.stringify(splitLanOther({lan:A.lan,others:[A.wan,A.wan,'']}).others),JSON.stringify([A.wan]))
// 全选三态
eq('select all',selectAllState(3,3),'all')
eq('select some',selectAllState(2,3),'some')
eq('select none',selectAllState(0,3),'none')
eq('select empty total',selectAllState(0,0),'none')
// 容器绑定卡只有局域网地址 + 自动/Tailscale 面板：派生面板 host+原端口
const D={manual:false,tailscaleClient:true,panelHost:'100.68.2.33',deriveTailscaleFromLan:true}
eq('derive only lan',pickAddress({lan:A.lan},'wan',D),'http://100.68.2.33:8080/')
eq('derive judged lan too',pickAddress({lan:A.lan},'lan',D),'http://100.68.2.33:8080/')
eq('derive beats wan domain',pickAddress({lan:A.lan,wan:A.wan},'wan',D),'http://100.68.2.33:8080/')
eq('explicit ts beats derive',pickAddress(A,'wan',D),A.custom)
eq('no derive flag falls back lan',pickAddress({lan:A.lan},'wan',{...D,deriveTailscaleFromLan:false}),A.lan)
eq('manual strict no derive',pickAddress({lan:A.lan},'lan',{...D,manual:true}),A.lan)
eq('panel lan host no derive',pickAddress({lan:A.lan},'wan',{...D,panelHost:'192.168.1.10'}),A.lan)
eq('derive keeps path',deriveTailscaleUrl('http://192.168.1.10:8096/web/index.html','nas.tail1234.ts.net'),'http://nas.tail1234.ts.net:8096/web/index.html')
eq('derive rejects wan addr',deriveTailscaleUrl('https://qb.example.com','100.68.2.33'),'')
eq('derive rejects lan panel',deriveTailscaleUrl(A.lan,'192.168.1.10'),'')
// IP 标签生成地址：按值分类参与选址（内网选 LAN 标签、自动+TS 选 TS 标签、外网域名优先）
const L={labels:['http://192.168.110.33:8080','http://100.68.2.33:8080']}
eq('label lan mode',pickAddress(L,'lan',{manual:true,tailscaleClient:false}),'http://192.168.110.33:8080')
eq('label auto ts',pickAddress(L,'wan',{manual:false,tailscaleClient:true}),'http://100.68.2.33:8080')
eq('label wan fallback ts',pickAddress(L,'wan',{manual:true,tailscaleClient:false}),'http://100.68.2.33:8080')
eq('label borrow',JSON.stringify(borrowCardAddresses('http://192.168.110.33:8080',[{lanUrl:'',wanUrl:'',labelUrls:L.labels}]).others),JSON.stringify(L.labels))
process.exit(fail?1:0)
