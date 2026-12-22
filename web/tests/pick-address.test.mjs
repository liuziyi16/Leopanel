import { pickAddress, borrowCardAddresses, hostPortKey } from '../src/utils.ts'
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
eq('borrow hit wan',borrowCardAddresses('http://192.168.1.10:8080',cards).wan,'https://qb.example.com')
eq('borrow hit custom',borrowCardAddresses('192.168.1.10:8080',cards).custom,'http://100.68.2.33:8080')
eq('borrow miss',borrowCardAddresses('http://192.168.1.10:8123',cards).wan,'')
eq('hostport default https',hostPortKey('https://qb.example.com'),'qb.example.com:443')
eq('hostport default http',hostPortKey('http://192.168.1.10'),'192.168.1.10:80')
process.exit(fail?1:0)
