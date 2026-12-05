(() => {
 const icon = p => '<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="'+p+'"/></svg>';
 const copyIcon=icon('M8 8h12v13H8zM16 8V3H3v13h5');
 const paths={'/':'M4 4h16v16H4zM4 10h16','/nps':'M3 4h7v6H3zM14 14h7v6h-7zM7 10v7h7','/nas':'M3 7h18v13H3zM3 7V4h7l3 3','/speed':'M4 19V9m5 10V5m5 14v-7m5 7V3','/agent':'M3 19h18M5 14l5-6 4 4 6-8','/api/info':'M8 5l-5 7 5 7m8-14 5 7-5 7m-3-15-2 16','/healthz':'M3 12h5l3-7 3 14 3-7h4','/settings':'M4 5h16M4 12h16M4 19h16M8 3v4m8 3v4m-6 3v4'};
 document.addEventListener('DOMContentLoaded',()=>{
  if(location.pathname==='/login'||location.pathname==='/logout'){try{history.replaceState(null,'','/')}catch{}}
  document.querySelectorAll('[data-metric-split]').forEach(el=>{const value=el.textContent.trim(),parts=value.split(/\s*\/\s*/);if(parts.length!==2)return;const leftUnit=parts[0].match(/\s+(B|KB|MB|GB|TB)$/i),rightUnit=parts[1].match(/\s+(B|KB|MB|GB|TB)$/i);if(leftUnit&&rightUnit&&leftUnit[1].toUpperCase()===rightUnit[1].toUpperCase())parts[0]=parts[0].slice(0,leftUnit.index);el.replaceChildren();const primary=document.createElement('b'),unit=document.createElement('span');primary.textContent=parts[0];unit.className='metric-unit';unit.textContent='/ '+parts[1];el.append(primary,unit)});
  document.querySelectorAll('[data-copy] .copy-hint').forEach(el=>{el.innerHTML=copyIcon;el.setAttribute('aria-label','复制地址')});
  document.querySelectorAll('.copy-field[data-copy]').forEach(el=>{const text=el.querySelector('.txt');if(text)text.textContent=el.dataset.copy;el.title='点击复制完整订阅地址'});
  document.querySelectorAll('.nav-item').forEach(a=>{const label=a.querySelector('span')?.textContent||a.textContent; a.setAttribute('aria-label',label);a.title=label;const pathname=new URL(a.href,location.href).pathname;if(!a.querySelector('svg'))a.insertAdjacentHTML('afterbegin',icon(paths[pathname]||'M4 4h16v16H4z'))});
  const nav=document.querySelector('.app>.sidenav'),heading=document.querySelector('.masthead .row>div:first-child');
  if(nav&&heading){
   const button=document.createElement('button');button.className='mobile-menu-toggle';button.type='button';button.setAttribute('aria-label','打开导航');button.setAttribute('aria-expanded','false');button.innerHTML=icon('M4 6h16M4 12h16M4 18h16');heading.prepend(button);
   const dialog=document.createElement('dialog');dialog.id='mobile-navigation';dialog.className='mobile-nav';dialog.setAttribute('aria-label','页面导航');
   dialog.innerHTML='<div class="mobile-nav-header"><span>页面导航</span><button type="button" class="close-nav" aria-label="关闭">'+icon('M6 6l12 12M18 6L6 18')+'</button></div>'+nav.outerHTML;
   dialog.querySelectorAll('.kbd').forEach(el=>el.remove());document.body.append(dialog);button.setAttribute('aria-controls',dialog.id);
   const reducedMotion=window.matchMedia('(prefers-reduced-motion: reduce)');let closeTimer=0,openFrame=0,closing=false;
   const finishClose=()=>{clearTimeout(closeTimer);if(dialog.open)dialog.close()};
   const closeNav=()=>{if(!dialog.open||closing)return;closing=true;cancelAnimationFrame(openFrame);dialog.classList.remove('is-visible');dialog.dataset.state='closing';button.setAttribute('aria-expanded','false');if(reducedMotion.matches)finishClose();else closeTimer=setTimeout(finishClose,240)};
   button.onclick=()=>{clearTimeout(closeTimer);cancelAnimationFrame(openFrame);closing=false;if(!dialog.open)dialog.showModal();document.documentElement.classList.add('mobile-navigation-open');button.setAttribute('aria-expanded','true');dialog.dataset.state='opening';void dialog.offsetWidth;openFrame=requestAnimationFrame(()=>{if(!dialog.open||closing)return;dialog.classList.add('is-visible');dialog.dataset.state='open'})};
   dialog.querySelector('.close-nav').onclick=closeNav;
   dialog.addEventListener('cancel',e=>{e.preventDefault();closeNav()});
   dialog.addEventListener('transitionend',e=>{if(e.target===dialog&&e.propertyName==='transform'&&closing)finishClose()});
   dialog.addEventListener('close',()=>{if(dialog.open)return;clearTimeout(closeTimer);cancelAnimationFrame(openFrame);closing=false;dialog.classList.remove('is-visible');dialog.dataset.state='closed';document.documentElement.classList.remove('mobile-navigation-open');button.setAttribute('aria-expanded','false');button.focus({preventScroll:true})});
   dialog.addEventListener('click',e=>{if(e.target===dialog)closeNav()});
  }
  document.querySelectorAll('table.tbl').forEach(table=>{if(table.querySelectorAll('tr:first-child>th').length>=4&&!table.closest('.tbl-wrap,.port-table-wrap')){const wrap=document.createElement('div');wrap.className='tbl-wrap';wrap.tabIndex=0;wrap.setAttribute('aria-label','表格，可横向滚动');table.replaceWith(wrap);wrap.append(table)}});
  initPorts();
  initLatency();
  initLatencyResultsOnly();
  initLatencyManualRun();
  const drawQR=box=>{if(!box||!box.dataset.url)return;const load=()=>{try{const q=window.qrcode(0,'M');q.addData(box.dataset.url);q.make();box.innerHTML=q.createSvgTag({cellSize:3,margin:10,scalable:true})}catch{box.textContent='可复制地址导入'}};if(window.qrcode)load();else{let script=document.getElementById('qr-library');if(!script){script=document.createElement('script');script.id='qr-library';script.src='https://cdn.jsdelivr.net/npm/qrcode-generator@1.4.4/qrcode.js';document.head.append(script)}script.addEventListener('load',load);script.addEventListener('error',()=>box.textContent='请复制地址导入')}};
  document.querySelectorAll('.qrbox[data-url]').forEach(box=>{if(!box.children.length)drawQR(box)});
  document.querySelectorAll('.qr-tab[data-qr-url]').forEach(btn=>btn.addEventListener('click',()=>{const card=btn.closest('.sb-qr-card');if(!card)return;card.querySelectorAll('.qr-tab').forEach(t=>{const on=t===btn;t.classList.toggle('active',on);t.setAttribute('aria-pressed',String(on))});const box=card.querySelector('.qrbox'),cap=card.querySelector('.sb-qr-cap');if(box){box.dataset.url=btn.dataset.qrUrl;drawQR(box)}if(cap&&btn.dataset.qrCap)cap.textContent=btn.dataset.qrCap}));
 });
 document.addEventListener('keydown',e=>{if((e.key==='Enter'||e.key===' ')&&e.target.matches('[data-copy][role=button]')){e.preventDefault();e.target.click()}});
 document.addEventListener('click',async e=>{const source=e.target.closest('[data-copy]');if(!source)return;e.preventDefault();const value=source.dataset.copy,status=source.closest('.manual-subscription')?.querySelector('.copy-status');try{if(navigator.clipboard&&window.isSecureContext)await navigator.clipboard.writeText(value);else{const t=document.createElement('textarea');t.value=value;t.style.cssText='position:fixed;opacity:0';document.body.append(t);try{t.select();if(!document.execCommand('copy'))throw Error()}finally{t.remove();source.focus({preventScroll:true})}}const hint=source.querySelector('.copy-hint');if(hint){hint.textContent='已复制';setTimeout(()=>hint.innerHTML=copyIcon,1300)}if(status)status.textContent=source.textContent.includes('Base64')?'Base64 已复制，请在客户端导入。':'节点链接已复制，请在客户端从剪贴板导入。'}catch{source.setAttribute('title','复制失败，请手动选择地址');if(status)status.textContent='复制失败，请选择上方文本框内容手动复制。'}});
 function initPorts(){const body=document.getElementById('live-port-rows'),note=document.getElementById('ports-updated');if(!body||!note)return;let rows=[],pending=false;const scope=document.getElementById('ports-scope');const endpoint=new URL('/nps?view=ports',location.href),session=new URL(location.href).searchParams.get('sk');if(session)endpoint.searchParams.set('sk',session);function render(){body.replaceChildren();const shown=rows.filter(x=>scope.value==='all'||[22,80,443,778,1080,9090].includes(x.port)||(x.port>=9400&&x.port<=9521));for(const row of shown){const tr=document.createElement('tr');[row.port,row.protocol,row.family,row.address,row.service||row.process,row.scope].forEach((value,index)=>{const td=document.createElement('td');td.textContent=String(value);if(index<4)td.className='mono';tr.append(td)});body.append(tr)}if(!shown.length){const tr=document.createElement('tr'),td=document.createElement('td');td.colSpan=6;td.textContent='当前范围没有监听／绑定端口';tr.append(td);body.append(tr)}}async function refresh(){if(pending)return;pending=true;try{const response=await fetch(endpoint.pathname+endpoint.search,{cache:'no-store'});if(!response.ok)throw Error('HTTP '+response.status);const data=await response.json();rows=data.rows;render();note.className='port-updated';note.textContent='系统实时读取 · 更新于 '+new Date(data.updated).toLocaleTimeString('zh-CN',{hour12:false})+' · 每15秒刷新；监听不等于公网可达'}catch{note.className='port-updated port-error';note.textContent='端口读取失败，保留上次结果。请重试。'}finally{pending=false}}scope.onchange=render;document.getElementById('ports-refresh').onclick=refresh;refresh();setInterval(()=>{if(!document.hidden)refresh()},15000)}
 function initLatency(){
  const dataNode=document.getElementById('latency-data'),mapHost=document.getElementById('latency-map'),summaryBody=document.getElementById('latency-summary-body'),chartDom=document.getElementById('myEchart');
  if(!dataNode||!mapHost||!summaryBody||!chartDom||!window.echarts)return;
  let data;try{data=JSON.parse(dataNode.textContent||'{}')}catch{return}
  let allRows=Array.isArray(data.rows)?data.rows:[];
  const summaryCount=document.getElementById('latency-summary-count'),summaryLabel=document.getElementById('latency-summary-label'),note=document.getElementById('latency-note'),stamp=document.getElementById('latency-stamp');
  const progress=document.getElementById('latency-progress'),progressLabel=document.getElementById('latency-progress-label'),progressBar=document.getElementById('latency-progress-bar'),progressValue=document.getElementById('latency-progress-value'),progressDetail=document.getElementById('latency-progress-detail');
  let carrier='all',scope='china',chart=null,selectedKey='';
  const escaped=value=>String(value??'').replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
  const fmt=value=>Number.isFinite(Number(value))&&Number(value)>0?(Number(value)/1000).toFixed(3)+'s':'—';
  const pct=value=>Number.isFinite(Number(value))?Number(value).toFixed(1).replace(/\.0$/,'')+'%':'—';
  const date=value=>{if(!value)return'暂无记录';const d=new Date(value);return Number.isNaN(d.getTime())?'暂无记录':d.toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',hour12:false}).replace(/\//g,'-')};
  const carrierName=value=>{const s=String(value||'');if(s.includes('电信'))return'电信';if(s.includes('联通'))return'联通';if(s.includes('移动'))return'移动';return'其他'};
  const rowCarrier=row=>carrierName(row.carrier||row.node_isp);
  const rowProvince=row=>String(row.province||row.node_province||'').trim();
  const provinceCode=value=>{const key=String(value||'').trim().replace(/省$|市$|自治区$|特别行政区$/,'');return ({北京:'110000',天津:'120000',河北:'130000',山西:'140000',内蒙古:'150000',辽宁:'210000',吉林:'220000',黑龙江:'230000',上海:'310000',江苏:'320000',浙江:'330000',安徽:'340000',福建:'350000',江西:'360000',山东:'370000',河南:'410000',湖北:'420000',湖南:'430000',广东:'440000',广西:'450000',海南:'460000',重庆:'500000',四川:'510000',贵州:'520000',云南:'530000',西藏:'540000',陕西:'610000',甘肃:'620000',青海:'630000',宁夏:'640000',新疆:'650000',台湾:'710000',香港:'810000',澳门:'820000'})[key]||''};
  const provinceArea=value=>{const key=String(value||'').trim().replace(/省$|市$|自治区$|特别行政区$/,'');return ({北京:'华北',天津:'华北',河北:'华北',山西:'华北',内蒙古:'华北',辽宁:'东北',吉林:'东北',黑龙江:'东北',上海:'华东',江苏:'华东',浙江:'华东',安徽:'华东',福建:'华东',江西:'华东',山东:'华东',河南:'华中',湖北:'华中',湖南:'华中',广东:'华南',广西:'华南',海南:'华南',重庆:'西南',四川:'西南',贵州:'西南',云南:'西南',西藏:'西南',陕西:'西北',甘肃:'西北',青海:'西北',宁夏:'西北',新疆:'西北',香港:'港澳台',澳门:'港澳台',台湾:'港澳台'})[key]||''};
  const rowCode=row=>String(row.code||row.node_code||'').trim()||provinceCode(rowProvince(row));
  const rowCountry=row=>String(row.country||row.node_country||'').trim();
  const rowArea=row=>{const raw=String(row.area_name||row.node_area_name||row.area||row.region||'').trim().replace(/地区$/,'');return raw||provinceArea(rowProvince(row))};
  const rowWorldCountry=row=>rowProvince(row)||String(row.city||row.node_city||row.node_name||'').trim()||'未知';
  const rowCity=row=>{const local=String(row.local||row.node_local||'');const parts=local.split('/').map(x=>x.trim()).filter(Boolean);return parts.at(-1)||String(row.city||row.node_city||row.node_name||rowProvince(row)||rowWorldCountry(row)||'未知观测点')};
  const rowName=row=>{const name=String(row.node_name||'').trim(),city=rowCity(row);return city&&city!==name?city:(name||city)};
  const isChina=row=>rowCode(row)!==''||rowCountry(row)==='中国';
  const chinaRows=()=>allRows.filter(isChina);
  const overseasRows=()=>allRows.filter(row=>!isChina(row));
  const valid=rows=>rows.filter(row=>row.measured===true&&Number.isFinite(Number(row.avg_ms))&&Number(row.avg_ms)>0);
  const timeout=row=>Number(row.loss_percent)>=100||(row.measured!==true&&Number(row.status)===0);
  const visibleRows=()=>{const base=scope==='china'?chinaRows():overseasRows();return carrier==='all'?base:base.filter(row=>rowCarrier(row)===carrier)};
  function summaryGroups(rows){
    const definitions=scope==='china'
      ?[['全部',rows],['中国电信',rows.filter(r=>rowCarrier(r)==='电信')],['中国移动',rows.filter(r=>rowCarrier(r)==='移动')],['中国联通',rows.filter(r=>rowCarrier(r)==='联通')],['华北地区',rows.filter(r=>rowArea(r)==='华北')],['东北地区',rows.filter(r=>rowArea(r)==='东北')],['华东地区',rows.filter(r=>rowArea(r)==='华东')],['华中地区',rows.filter(r=>rowArea(r)==='华中')],['华南地区',rows.filter(r=>rowArea(r)==='华南')],['西南地区',rows.filter(r=>rowArea(r)==='西南')],['西北地区',rows.filter(r=>rowArea(r)==='西北')],['港澳台地区',rows.filter(r=>rowArea(r)==='港澳台'||['香港','澳门','台湾'].includes(rowProvince(r)))]]
      :[['全部',rows],['亚洲',rows.filter(r=>rowArea(r)==='亚洲')],['欧洲',rows.filter(r=>rowArea(r)==='欧洲')],['非洲',rows.filter(r=>rowArea(r)==='非洲')],['大洋洲',rows.filter(r=>rowArea(r)==='大洋洲')],['南美洲',rows.filter(r=>rowArea(r)==='南美洲')],['北美洲',rows.filter(r=>rowArea(r)==='北美洲')]];
    return definitions.map(([label,items])=>({label,items,key:scope+'\u0000'+label}));
  }
  function endpoints(rows){
    const good=valid(rows).slice().sort((a,b)=>Number(a.avg_ms)-Number(b.avg_ms));
    return {fast:good[0]||null,slow:good.at(-1)||null,avg:good.length?good.reduce((sum,row)=>sum+Number(row.avg_ms),0)/good.length:null};
  }
  function endpoint(row){return row?'<span class="endpoint-line"><span class="endpoint-name">'+escaped(rowName(row))+'</span><span class="endpoint-ms">'+escaped(fmt(Number(row.avg_ms)))+'</span></span>':'<span class="secondary">—</span>'}
  function renderProgress(){
    const allocated=Number(data.allocated)||0,returned=Number(data.returned)||0;
    if(!allocated){progress.hidden=true;return}
    progress.hidden=false;const value=Math.max(0,Math.min(100,returned*100/allocated));progressLabel.textContent=allocated+' 个节点参与检测，当前进度：';progressBar.value=value;progressBar.setAttribute('aria-valuetext',returned+' / '+allocated+' 个节点已返回');progressValue.textContent=value.toFixed(1).replace(/\.0$/,'')+'%';progressDetail.textContent='已返回 '+returned+' / '+allocated+' 点'+(data.status==='partial'?' · 本轮部分返回':' · 本轮已结束')+(Number(data.measured)?' · 有效测量 '+Number(data.measured)+' 点':'');
  }
  function renderSummary(){
    const rows=visibleRows(),groups=summaryGroups(rows);
    summaryBody.innerHTML=groups.map(item=>{const stats=endpoints(item.items),active=selectedKey===item.key;return'<tr class="'+(active?'selected':'')+'" data-group-key="'+escaped(item.key)+'"><td><button class="summary-group" type="button" data-group-key="'+escaped(item.key)+'">'+escaped(item.label)+'</button></td><td>'+endpoint(stats.fast)+'</td><td>'+endpoint(stats.slow)+'</td><td class="avg">'+escaped(fmt(stats.avg))+'</td></tr>'}).join('');
    summaryLabel.textContent=scope==='china'?'区域 / 运营商':'区域';
    summaryCount.textContent=(data.allocated?data.allocated+' 个节点参与检测 · ':'')+(valid(rows).length?'有效 '+valid(rows).length+' 点':'暂无有效观测');
  }
  function mapGroups(rows){
    const groups=new Map();
    for(const row of rows){
      const key=scope==='china'?rowCode(row):rowWorldCountry(row);
      if(!key)continue;
      let item=groups.get(key);if(!item)item={name:scope==='china'?rowProvince(row)||'未知':rowWorldCountry(row),rows:[]};
      item.rows.push(row);groups.set(key,item);
    }
    return [...groups.values()].map(item=>{const good=valid(item.rows),avg=good.length?good.reduce((sum,row)=>sum+Number(row.avg_ms),0)/good.length/1000:999999999;return{name:item.name,value:avg,detail:item.rows}});
  }
  function tooltipHTML(params){
    const item=params.data||{},rows=Array.isArray(item.detail)?item.detail:[],good=valid(rows),avg=Number(item.value),failed=rows.length-good.length,successRate=rows.length?Math.round(good.length*100/rows.length):0;
    if(!rows.length)return '<div class="kkce-tip"><div class="kkce-tip-head"><strong>'+escaped(item.name||params.name||'地区')+'</strong><span>暂无观测结果</span></div><div class="kkce-tip-foot">当前区域没有可用测点数据</div></div>';
    const ordered=rows.slice().sort((a,b)=>Number(a.avg_ms||Infinity)-Number(b.avg_ms||Infinity)).slice(0,10),shown=avg===999999999?'超时':fmt(avg*1000),fast=good.length?fmt(Math.min(...good.map(r=>Number(r.avg_ms)))):'—';
    let html='<div class="kkce-tip"><div class="kkce-tip-head"><strong>'+escaped(item.name||params.name||'地区')+'</strong><span>'+rows.length+' 个节点</span></div><div class="kkce-tip-stats"><span>平均 <b>'+escaped(shown)+'</b></span><span>最快 <b>'+escaped(fast)+'</b></span><span>成功率 <b>'+successRate+'%</b></span></div><div class="kkce-tip-list"><div class="kkce-tip-columns"><span>线路 / 城市</span><span>延迟</span><span>丢包</span></div>';
    html+=ordered.map(row=>'<div class="kkce-tip-row"><span><i data-carrier="'+escaped(rowCarrier(row))+'">['+escaped(rowCarrier(row))+']</i>'+escaped(rowName(row))+'</span><b class="'+(timeout(row)?'timeout':'')+'">'+(timeout(row)?'超时':escaped(fmt(Number(row.avg_ms))))+'</b><small>'+escaped(pct(Number(row.loss_percent)))+'</small></div>').join('');
    if(rows.length>ordered.length)html+='<div class="kkce-tip-more">… 其余 '+(rows.length-ordered.length)+' 个观测点见 /speed</div>';
    return html+'</div><div class="kkce-tip-foot">'+(failed?'异常/未返回 '+failed+' 个 · ':'')+'悬浮显示前 10 条</div></div>';
  }
  function tooltipPosition(point,params,dom,rect,size){
    const box=dom&&dom.getBoundingClientRect?dom.getBoundingClientRect():null,tw=box?.width||size?.contentSize?.[0]||0,th=box?.height||size?.contentSize?.[1]||0,host=chartDom.getBoundingClientRect(),gap=12,vw=window.innerWidth,vh=window.innerHeight;
    let x=point[0]+gap,y=point[1]-th-gap;
    if(host.left+x+tw>vw-gap)x=point[0]-tw-gap;
    if(host.top+y<gap)y=point[1]+gap;
    return [x,y];
  }
  function renderMap(){
    if(!chart)chart=window.echarts.init(chartDom);
    if(!window.echarts.getMap('china'))return;
    if(!window.echarts.getMap('kkce-world')&&window.WORLD_DATA)window.echarts.registerMap('kkce-world',window.WORLD_DATA);
    const world=scope==='overseas',mapName=world?'kkce-world':'china',items=mapGroups(visibleRows());
    const option={
      animation:false,
      animationDuration:0,
      animationDurationUpdate:0,
      tooltip:{trigger:'item',appendToBody:true,backgroundColor:'transparent',borderWidth:0,padding:0,extraCssText:'box-shadow:none;',position:tooltipPosition,formatter:tooltipHTML},
      visualMap:{show:true,type:'piecewise',left:0,bottom:0,orient:'horizontal',inverse:false,itemWidth:14,itemHeight:14,itemGap:10,textStyle:{fontSize:11,color:'#515966'},pieces:[{value:999999999,label:'超时',color:'#e61610'},{gt:10,label:'>10s',color:'#e61610'},{gt:3,lte:10,label:'3s–10s',color:'#f69833'},{gt:1,lte:3,label:'1s–3s',color:'#bef663'},{gt:.5,lte:1,label:'0.5s–1s',color:'#42dd3f'},{gt:0,lte:.5,label:'≤0.5s',color:'#24aa1d'}]},
      geo:{map:mapName,roam:false,zoom:world?1.05:1.15,label:{show:false},itemStyle:{areaColor:'#e7e9eb',borderColor:'#fff',borderWidth:.8},emphasis:{itemStyle:{areaColor:'#cde8ff'}}},
      series:[{type:'map',map:mapName,roam:false,zoom:world?1.05:1.15,label:{show:false},selectedMode:false,itemStyle:{areaColor:'#e7e9eb',borderColor:'#fff',borderWidth:.8},emphasis:{itemStyle:{areaColor:'#cde8ff'}},data:items}]
    };
    chart.setOption(option,true);chart.resize();
  }
  function renderStamp(){const suffix=data.stale?' · 上次成功结果':data.status==='partial'?' · 部分返回':'';if(stamp)stamp.textContent='每 30 分钟自动观测 · '+date(data.measured_at)+suffix;if(note)note.textContent=data.stale?'Worker 暂时不可达，当前显示上一次成功结果。':data.status==='partial'?'本轮只返回部分测点；未返回、超时和无观测区域已单独标记。':'只显示 Worker 最近一次已返回的真实结果；未返回、超时和无观测区域单独保留。';}
  function renderAll(){renderMap();renderSummary();renderProgress();renderStamp()}
  document.querySelectorAll('#latency .latency-filter').forEach(button=>button.addEventListener('click',()=>{carrier=button.dataset.carrier||'all';document.querySelectorAll('#latency .latency-filter').forEach(item=>{const active=item===button;item.classList.toggle('active',active);item.setAttribute('aria-pressed',active?'true':'false')});selectedKey='';renderAll()}));
  document.querySelectorAll('#latency .latency-scope-tabs [data-scope]').forEach(button=>button.addEventListener('click',event=>{event.preventDefault();scope=button.dataset.scope||'china';selectedKey='';document.querySelectorAll('#latency .latency-scope-tabs [data-scope]').forEach(item=>{const active=item===button;item.classList.toggle('active',active);item.setAttribute('aria-selected',String(active));item.tabIndex=active?0:-1});button.blur();document.getElementById('latency-summary-results')?.setAttribute('aria-labelledby',scope==='china'?'latency-china-tab':'latency-overseas-tab');renderAll();requestAnimationFrame(()=>{if(document.activeElement&&typeof document.activeElement.blur==='function')document.activeElement.blur()})}));
  summaryBody.addEventListener('click',event=>{const button=event.target.closest?.('[data-group-key]');if(button){selectedKey=button.dataset.groupKey||'';renderSummary()}});
  window.addEventListener('resize',()=>chart?.resize());
  window.__applyLatencySnapshot=next=>{if(!next||!Array.isArray(next.rows))return;data=next;allRows=next.rows;dataNode.textContent=JSON.stringify(next);renderAll()};
  renderAll();
 }
 function initLatencyLegacy(){
  const dataNode=document.getElementById('latency-data'),mapHost=document.getElementById('latency-map'),summaryBody=document.getElementById('latency-summary-body'),resultBody=document.getElementById('latency-result-body');
  if(!dataNode||!mapHost||!summaryBody)return;
  let data;try{data=JSON.parse(dataNode.textContent||'{}')}catch{return}
  let allRows=Array.isArray(data.rows)?data.rows:[];
  const svg=mapHost.querySelector('#china-map');
  const tooltip=document.getElementById('latency-tooltip'),tooltipContent=document.getElementById('latency-tooltip-content'),closeTooltip=document.getElementById('latency-close-tooltip');
  const summaryCount=document.getElementById('latency-summary-count'),summaryLabel=document.getElementById('latency-summary-label'),resultScope=document.getElementById('latency-result-scope'),resultCount=document.getElementById('latency-result-count'),clearRegion=document.getElementById('latency-clear-region'),note=document.getElementById('latency-note'),stamp=document.getElementById('latency-stamp');
  const progress=document.getElementById('latency-progress'),progressLabel=document.getElementById('latency-progress-label'),progressBar=document.getElementById('latency-progress-bar'),progressValue=document.getElementById('latency-progress-value'),progressDetail=document.getElementById('latency-progress-detail');
  if(!svg||!tooltip||!tooltipContent||!closeTooltip)return;
  let carrier='all',scope='china',selection=null,pinned=false,tooltipCode=null,lastFocused=null;
  const fmt=value=>Number.isFinite(Number(value))&&Number(value)>0?Number(value).toFixed(1).replace(/\.0$/,'')+' ms':'—';
  const pct=value=>Number.isFinite(Number(value))?Number(value).toFixed(1).replace(/\.0$/,'')+'%':'—';
  const date=value=>{if(!value)return'暂无记录';const d=new Date(value);return Number.isNaN(d.getTime())?'暂无记录':d.toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',hour12:false}).replace(/\//g,'-')};
  const carrierName=value=>['电信','联通','移动'].includes(String(value||''))?String(value):'其他';
  const rowCarrier=row=>carrierName(row.carrier||row.node_isp);
  const rowCode=row=>String(row.code||'');
  const rowProvince=row=>String(row.province||'').trim();
  const rowCountry=row=>String(row.country||row.node_country||'').trim();
  const rowCity=row=>{const local=String(row.local||'');const parts=local.split('/').map(x=>x.trim()).filter(Boolean);return parts.at(-1)||String(row.city||row.node_name||rowProvince(row)||rowCountry(row)||'未知观测点')};
  const rowRegion=row=>rowProvince(row)||rowCountry(row)||'地区待定位';
  const rowName=row=>{const city=rowCity(row),name=String(row.node_name||'');return city&&city!==name?city:(name||city)};
  const valid=rows=>rows.filter(row=>row.measured===true&&Number.isFinite(Number(row.avg_ms))&&Number(row.avg_ms)>0);
  const timeout=row=>Number(row.loss_percent)>=100||(row.measured!==true&&Number(row.status)===0);
  const bin=rows=>{const good=valid(rows);if(!good.length)return rows.some(timeout)?'bin-timeout':'bin-empty';const value=Math.min(...good.map(row=>Number(row.avg_ms)));return value<=50?'bin-fast':value<=100?'bin-good':value<=200?'bin-fair':value<=250?'bin-medium':'bin-slow'};
  const chinaRows=()=>allRows.filter(row=>rowCode(row)||rowCountry(row)==='中国');
  const overseasRows=()=>allRows.filter(row=>!rowCode(row)&&rowCountry(row)!=='中国');
  const visibleRows=()=>{const base=scope==='china'?chinaRows():overseasRows();return carrier==='all'?base:base.filter(row=>rowCarrier(row)===carrier)};
  const mapRows=()=>visibleRows().filter(row=>rowCode(row));
  const provinceName=path=>String(path?.getAttribute('aria-label')||'地区').split('，')[0];
  const escaped=value=>String(value??'').replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
  const lossMarkup=row=>escaped(pct(Number(row.loss_percent)))+(row.sample_goal&&row.sample_count<row.sample_goal?'<small class="sample-note">'+escaped(row.sample_count+'/'+row.sample_goal+' 次')+'</small>':'');
  const endpoint=row=>row?'<span class="endpoint-name">'+escaped(rowName(row))+'</span><span class="endpoint-ms">'+escaped(fmt(Number(row.avg_ms)))+'</span>':'<span class="secondary">—</span>';
  const groupKey=(label,line)=>label+'\u0000'+line;
  function grouped(rows){
    const groups=new Map();
    for(const row of rows){
      const label=rowRegion(row),line=rowCarrier(row),key=groupKey(label,line);let item=groups.get(key);
      if(!item)item={key,label,line,rows:[],min:null,max:null,total:0,count:0};
      item.rows.push(row);const value=Number(row.avg_ms);if(row.measured===true&&value>0){item.min=item.min==null?value:Math.min(item.min,value);item.max=item.max==null?value:Math.max(item.max,value);item.total+=value;item.count++}groups.set(key,item);
    }
    return [...groups.values()].map(item=>({...item,average:item.count?item.total/item.count:null})).sort((a,b)=>(a.average??Infinity)-(b.average??Infinity)||a.label.localeCompare(b.label,'zh-CN'));
  }
  function renderProgress(){
    const allocated=Number(data.allocated)||0,returned=Number(data.returned)||0;
    if(!allocated){progress.hidden=true;return}
    progress.hidden=false;const value=Math.max(0,Math.min(100,returned*100/allocated));progressLabel.textContent=allocated+' 个监测点参与测试，当前进度：';progressBar.value=value;progressBar.setAttribute('aria-valuetext',returned+' / '+allocated+' 个监测点已返回');progressValue.textContent=value.toFixed(1).replace(/\.0$/,'')+'%';progressDetail.textContent='已返回 '+returned+' / '+allocated+' 点'+(data.status==='partial'?' · 本轮部分返回':' · 本轮已结束')+(Number(data.measured)?' · 有效测量 '+Number(data.measured)+' 点':'');
  }
  function renderMap(){
    const rows=mapRows();
    svg.querySelectorAll('.province[data-code]').forEach(path=>{const code=String(path.dataset.code||''),subset=rows.filter(row=>rowCode(row)===code),good=valid(subset),selected=selection?.kind==='province'&&selection.id===code;path.setAttribute('class','province '+bin(subset)+(selected?' selected':''));path.setAttribute('aria-label',provinceName(path)+'，'+(subset.length?subset.length+'个观测点，最快'+(good.length?fmt(Math.min(...good.map(row=>Number(row.avg_ms)))):'无成功回显'):'暂无观测'))});
  }
  function renderSummary(){
    const rows=visibleRows(),groups=grouped(rows);summaryBody.innerHTML=groups.map(item=>{const good=valid(item.rows).sort((a,b)=>Number(a.avg_ms)-Number(b.avg_ms));return'<tr data-group-key="'+escaped(item.key)+'"><td><button class="summary-group" type="button" data-group-key="'+escaped(item.key)+'">'+escaped(item.label)+'</button><small>'+escaped(item.line)+'</small></td><td>'+endpoint(good[0])+'</td><td>'+endpoint(good.at(-1))+'</td><td class="avg">'+escaped(fmt(item.average))+'</td></tr>'}).join('')||'<tr><td colspan="4" class="secondary">当前范围暂未取得观测结果。</td></tr>';
    summaryLabel.textContent=scope==='china'?'地区 / 运营商':'区域 / 运营商';summaryCount.textContent=groups.length?groups.length+' 个区域/运营商 · 有效 '+valid(rows).length+' 点':'暂无有效观测';
  }
  function filteredResults(){
    let rows=visibleRows();
    if(selection?.kind==='province')rows=rows.filter(row=>rowCode(row)===selection.id);
    if(selection?.kind==='group')rows=rows.filter(row=>groupKey(rowRegion(row),rowCarrier(row))===selection.key);
    return rows;
  }
  function renderResults(){
    if(!resultBody)return;
    const rows=filteredResults();resultBody.innerHTML=rows.map(row=>{const isTimeout=timeout(row),hasValue=row.measured===true&&Number(row.avg_ms)>0,text=isTimeout?'超时':hasValue?'有回显':Number(row.status)===0?'未返回':'测试失败',region=rowRegion(row);return'<tr><td>'+escaped(rowName(row))+'<small>'+escaped(region)+'</small></td><td>'+escaped(rowCarrier(row))+'<small>'+escaped(row.isp||row.node_isp||'')+'</small></td><td class="'+(isTimeout?'timeout':'')+'">'+(isTimeout?'超时':escaped(fmt(Number(row.avg_ms))))+'</td><td>'+lossMarkup(row)+'</td><td><span class="state '+(isTimeout?'bad':hasValue?'':'unknown')+'">'+text+'</span></td></tr>'}).join('')||'<tr><td colspan="5" class="secondary">当前筛选下暂无观测点。</td></tr>';resultCount.textContent='共 '+rows.length+' 个观测点';resultScope.textContent=selection?.label||(scope==='china'?'中国地区':'海外地区');clearRegion.hidden=!selection;
    if(resultCount)resultCount.textContent='共 '+rows.length+' 个观测点';
    if(resultScope)resultScope.textContent=selection?.label||(scope==='china'?'中国地区':'海外地区');
    if(clearRegion)clearRegion.hidden=!selection;
  }
  function renderStamp(){const suffix=data.stale?' · 上次成功结果':data.status==='partial'?' · 部分返回':'';if(stamp)stamp.textContent='每 30 分钟自动观测 · '+date(data.measured_at)+suffix;if(note)note.textContent=data.stale?'Worker 暂时不可达，当前显示上一次成功结果。':data.status==='partial'?'本轮只返回部分测点；未返回、超时和无观测区域已单独标记。':'只显示 Worker 最近一次已返回的真实结果；未返回、超时和无观测区域单独保留，不会伪装成 0ms。';}
  function renderAll(){renderMap();renderSummary();renderResults();renderProgress();renderStamp();if(tooltipCode)showTooltip(tooltipCode,null,pinned);}
  function positionTooltip(event,anchor){const rect=anchor?.getBoundingClientRect(),x=event?.clientX??rect?.right??window.innerWidth/2,y=event?.clientY??rect?.top??100,width=tooltip.offsetWidth,height=tooltip.offsetHeight;let left=x+18,top=y+12;if(left+width>window.innerWidth-12)left=x-width-18;if(top+height>window.innerHeight-12)top=Math.max(12,window.innerHeight-height-12);tooltip.style.left=Math.max(12,left)+'px';tooltip.style.top=Math.max(12,top)+'px';}
  function showTooltip(code,event,fix=false){if(pinned&&!fix)return;const rows=mapRows().filter(row=>rowCode(row)===code),good=valid(rows),shown=rows.slice(0,10),hidden=Math.max(0,rows.length-shown.length),name=provinceName(svg.querySelector('[data-code="'+CSS.escape(code)+'"]'));tooltipCode=code;pinned=fix;tooltipContent.innerHTML='<div class="tooltip-heading"><strong>'+escaped(name)+'</strong><span>'+rows.length+' 个观测点</span></div>'+(rows.length?'<div class="tooltip-fastest">最快响应 <strong>'+escaped(good.length?fmt(Math.min(...good.map(row=>Number(row.avg_ms)))):'暂无成功回显')+'</strong></div><ul class="tooltip-table"><li class="tooltip-columns"><span>线路 / 城市</span><span>延迟</span><span>丢包</span></li>'+shown.map(row=>'<li><span class="tt-name"><span class="tt-carrier" data-line="'+escaped(rowCarrier(row))+'">['+escaped(rowCarrier(row))+']</span>'+escaped(rowName(row))+'</span><span class="tt-latency '+(timeout(row)?'timeout':'')+'">'+(timeout(row)?'超时':escaped(fmt(Number(row.avg_ms))))+'</span><span class="tt-loss">'+lossMarkup(row)+'</span></li>').join('')+'</ul>':'<p class="tooltip-empty">本轮未取得此地区的观测点。<br>未观测不等于超时。</p>')+'<p class="tooltip-footer">'+(hidden?'悬浮层显示前 10 条，另有 '+hidden+' 条见下方观测结果。':'观测结果已在下方完整展示。')+' '+(fix?'已固定 · Esc 或关闭返回':'点击省份固定查看')+' · '+date(data.measured_at)+'</p>';tooltip.hidden=false;closeTooltip.hidden=!fix;if(event||!tooltip.style.left)positionTooltip(event,svg.querySelector('[data-code="'+CSS.escape(code)+'"]'));}
  function hideTooltip(restore=false){tooltip.hidden=true;tooltipCode=null;pinned=false;closeTooltip.hidden=true;if(restore&&lastFocused&&typeof lastFocused.focus==='function')lastFocused.focus({preventScroll:true});}
  function chooseProvince(code,event){const path=svg.querySelector('[data-code="'+CSS.escape(code)+'"]');lastFocused=event?.target?.closest?.('.province')||document.activeElement;scope='china';selection={kind:'province',id:code,label:provinceName(path)};renderAll();showTooltip(code,event,true);}
  mapHost.addEventListener('pointerover',event=>{const path=event.target.closest?.('.province');if(path&&!pinned)showTooltip(path.dataset.code,event)});
  mapHost.addEventListener('pointermove',event=>{if(tooltipCode&&!pinned)positionTooltip(event)});
  mapHost.addEventListener('pointerout',event=>{if(!pinned&&!event.relatedTarget?.closest?.('#latency-tooltip'))hideTooltip()});
  tooltip.addEventListener('pointerleave',()=>{if(!pinned)hideTooltip()});
  mapHost.addEventListener('focusin',event=>{const path=event.target.closest?.('.province');if(path&&!pinned)showTooltip(path.dataset.code,null)});
  mapHost.addEventListener('focusout',()=>{if(!pinned)hideTooltip()});
  mapHost.addEventListener('click',event=>{const path=event.target.closest?.('.province');if(path)chooseProvince(path.dataset.code,event)});
  mapHost.addEventListener('keydown',event=>{const path=event.target.closest?.('.province');if(path&&['Enter',' '].includes(event.key)){event.preventDefault();chooseProvince(path.dataset.code,event)}});
  closeTooltip.addEventListener('click',()=>{selection=null;hideTooltip(true);renderAll()});
  window.addEventListener('resize',()=>{if(tooltipCode&&pinned)positionTooltip(null,svg.querySelector('[data-code="'+CSS.escape(tooltipCode)+'"]'))});
  document.addEventListener('keydown',event=>{if(event.key==='Escape'&&pinned){event.preventDefault();selection=null;hideTooltip(true);renderAll()}});
  document.querySelectorAll('.latency-filter').forEach(button=>button.addEventListener('click',()=>{carrier=button.dataset.carrier||'all';document.querySelectorAll('.latency-filter').forEach(item=>{const active=item===button;item.classList.toggle('active',active);item.setAttribute('aria-pressed',active?'true':'false')});selection=null;hideTooltip();renderAll()}));
  document.querySelectorAll('[data-scope]').forEach(button=>button.addEventListener('click',()=>{scope=button.dataset.scope||'china';selection=null;hideTooltip();document.querySelectorAll('[data-scope]').forEach(item=>{const active=item===button;item.classList.toggle('active',active);item.setAttribute('aria-selected',String(active));item.tabIndex=active?0:-1});document.getElementById('latency-summary-results')?.setAttribute('aria-labelledby',scope==='china'?'latency-china-tab':'latency-overseas-tab');renderAll()}));
  summaryBody.addEventListener('click',event=>{const button=event.target.closest?.('[data-group-key]');if(!button)return;const key=button.dataset.groupKey;const group=grouped(visibleRows()).find(item=>item.key===key);if(group){selection={kind:'group',key,label:group.label+' · '+group.line};renderResults()}});
  if(clearRegion)clearRegion.addEventListener('click',()=>{selection=null;hideTooltip();renderAll()});
  window.__applyLatencySnapshot=next=>{if(!next||!Array.isArray(next.rows))return;data=next;allRows=next.rows;dataNode.textContent=JSON.stringify(next);renderAll()};
  renderAll();
 }
 function initLatencyResultsOnly(){
  const dataNode=document.getElementById('latency-data'),resultBody=document.getElementById('latency-result-body');
  if(!dataNode||!resultBody||document.getElementById('latency-map'))return;
  let data;try{data=JSON.parse(dataNode.textContent||'{}')}catch{return}
  let allRows=Array.isArray(data.rows)?data.rows:[];
  const resultScope=document.getElementById('latency-result-scope'),resultCount=document.getElementById('latency-result-count'),clearRegion=document.getElementById('latency-clear-region');
  let carrier='all',scope='all',selection=null;
  const fmt=value=>Number.isFinite(Number(value))&&Number(value)>0?Number(value).toFixed(1).replace(/\.0$/,'')+' ms':'—';
  const pct=value=>Number.isFinite(Number(value))?Number(value).toFixed(1).replace(/\.0$/,'')+'%':'—';
  const carrierName=value=>['电信','联通','移动'].includes(String(value||''))?String(value):'其他';
  const rowCarrier=row=>carrierName(row.carrier||row.node_isp);
  const rowCode=row=>String(row.code||'');
  const rowProvince=row=>String(row.province||'').trim();
  const rowCountry=row=>String(row.country||row.node_country||'').trim();
  const rowCity=row=>{const local=String(row.local||'');const parts=local.split('/').map(x=>x.trim()).filter(Boolean);return parts.at(-1)||String(row.city||row.node_name||rowProvince(row)||rowCountry(row)||'未知观测点')};
  const rowRegion=row=>rowProvince(row)||rowCountry(row)||'地区待定位';
  const rowName=row=>{const city=rowCity(row),name=String(row.node_name||'');return city&&city!==name?city:(name||city)};
  const timeout=row=>Number(row.loss_percent)>=100||(row.measured!==true&&Number(row.status)===0);
  const chinaRows=()=>allRows.filter(row=>rowCode(row)||rowCountry(row)==='中国');
  const overseasRows=()=>allRows.filter(row=>!rowCode(row)&&rowCountry(row)!=='中国');
  const visibleRows=()=>{const base=scope==='china'?chinaRows():scope==='overseas'?overseasRows():allRows;return carrier==='all'?base:base.filter(row=>rowCarrier(row)===carrier)};
  const escaped=value=>String(value??'').replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
  const lossMarkup=row=>escaped(pct(Number(row.loss_percent)))+(row.sample_goal&&row.sample_count<row.sample_goal?'<small class="sample-note">'+escaped(row.sample_count+'/'+row.sample_goal+' 次')+'</small>':'');
  function render(){
   let rows=visibleRows();
   if(selection?.kind==='province')rows=rows.filter(row=>rowCode(row)===selection.id);
   if(selection?.kind==='group')rows=rows.filter(row=>rowRegion(row)===selection.region&&rowCarrier(row)===selection.carrier);
   resultBody.innerHTML=rows.map(row=>{const isTimeout=timeout(row),hasValue=row.measured===true&&Number(row.avg_ms)>0,text=isTimeout?'超时':hasValue?'有回显':Number(row.status)===0?'未返回':'测试失败',region=rowRegion(row);return'<tr><td>'+escaped(rowName(row))+'<small>'+escaped(region)+'</small></td><td>'+escaped(rowCarrier(row))+'<small>'+escaped(row.isp||row.node_isp||'')+'</small></td><td class="'+(isTimeout?'timeout':'')+'">'+(isTimeout?'超时':escaped(fmt(Number(row.avg_ms))))+'</td><td>'+lossMarkup(row)+'</td><td><span class="state '+(isTimeout?'bad':hasValue?'':'unknown')+'">'+text+'</span></td></tr>'}).join('')||'<tr><td colspan="5" class="secondary">当前筛选下暂无观测点。</td></tr>';
   resultCount.textContent='共 '+rows.length+' 个观测点';resultScope.textContent=selection?.label||(scope==='china'?'中国地区':scope==='overseas'?'海外地区':'全部地区');clearRegion.hidden=!selection;
  }
  document.querySelectorAll('#latency-results .latency-filter').forEach(button=>button.addEventListener('click',()=>{carrier=button.dataset.carrier||'all';document.querySelectorAll('#latency-results .latency-filter').forEach(item=>{const active=item===button;item.classList.toggle('active',active);item.setAttribute('aria-pressed',active?'true':'false')});selection=null;render()}));
  document.querySelectorAll('#latency-results [data-scope]').forEach(button=>button.addEventListener('click',()=>{scope=button.dataset.scope||'all';selection=null;document.querySelectorAll('#latency-results [data-scope]').forEach(item=>{const active=item===button;item.classList.toggle('active',active);item.setAttribute('aria-selected',String(active));item.tabIndex=active?0:-1});render()}));
  clearRegion.addEventListener('click',()=>{selection=null;render()});
  render();
 }
 function initLatencyManualRun(){
  const buttons=[...document.querySelectorAll('[data-latency-run]')];
  if(!buttons.length)return;
  const stamp=document.getElementById('latency-stamp'),statusText=()=>document.querySelector('#latency-results .result-scope .h-sub');
  let running=false;
  const setText=value=>{buttons.forEach(button=>{button.textContent=value;button.disabled=running})};
  buttons.forEach(button=>button.addEventListener('click',async()=>{
   if(running)return;
   running=true;setText('测试请求中…');
   try{
    const runUrl=new URL('/api/latency/run',location.href),sk=new URL(location.href).searchParams.get('sk');
    if(sk)runUrl.searchParams.set('sk',sk);
    const response=await fetch(runUrl.pathname+runUrl.search,{method:'POST',headers:{'Accept':'application/json'},credentials:'same-origin',cache:'no-store'});
    if(!response.ok)throw new Error('HTTP '+response.status);
    const data=await response.json().catch(()=>({}));
    const current=data.current_run?.status||'running';
    if(stamp)stamp.textContent='已发起手动观测 · 正在采集最新结果…';
    const speedStatus=statusText();if(speedStatus)speedStatus.textContent='已发起手动观测 · 正在采集最新结果…';
    setText('采集中…');
    const prevAt=(()=>{try{return JSON.parse(document.getElementById('latency-data')?.textContent||'{}').measured_at||''}catch{return''}})();
    const latestUrl=new URL('/api/latency/latest',location.href);latestUrl.searchParams.set('fresh','1');if(sk)latestUrl.searchParams.set('sk',sk);
    let updated=false;
    for(let i=0;i<18;i++){
      await new Promise(r=>setTimeout(r,2000));
      try{
        const lr=await fetch(latestUrl.pathname+latestUrl.search,{headers:{'Accept':'application/json'},credentials:'same-origin',cache:'no-store'});
        if(!lr.ok)continue;
        const next=await lr.json();
        if(next&&Array.isArray(next.rows)&&next.rows.length){
          if(typeof window.__applyLatencySnapshot==='function')window.__applyLatencySnapshot(next);
          if(next.measured_at&&next.measured_at!==prevAt&&(next.status==='finished'||next.status==='partial')){updated=true;break}
        }
      }catch{}
    }
    running=false;setText('立即测试');
    if(!updated&&stamp)stamp.textContent='观测仍在后台更新 · 已保留当前结果';
   }catch{
    running=false;setText('立即测试');
    if(stamp)stamp.textContent='手动观测发起失败，请稍后重试';
    const speedStatus=statusText();if(speedStatus)speedStatus.textContent='手动观测发起失败，请稍后重试';
   }
  }));
 }
})();
