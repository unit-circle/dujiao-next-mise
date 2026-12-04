// Read-only browser scenarios against synthetic local APIs. No real account, order or payment.
const {chromium}=require(process.env.MISE_PLAYWRIGHT);
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),http=require('node:http'),crypto=require('node:crypto');
const root=path.resolve(process.env.MISE_DIST||'frontend/user/dist'),output=process.env.MISE_QA_OUTPUT;
if(!output||!fs.existsSync(path.join(root,'index.html')))throw Error('Built assets and output directory required');
fs.mkdirSync(output,{recursive:true});
const sha=b=>crypto.createHash('sha256').update(b).digest('hex');
const assets={};function inventory(dir){for(const f of fs.readdirSync(dir,{withFileTypes:true})){const p=path.join(dir,f.name);if(f.isDirectory())inventory(p);else assets[path.relative(root,p).replaceAll('\\','/')]=sha(fs.readFileSync(p));}}inventory(root);
const server=http.createServer((req,res)=>{try{const url=new URL(req.url,'http://localhost');let p=path.resolve(root,'.'+decodeURIComponent(url.pathname));if(!p.startsWith(root+path.sep)&&p!==root){res.writeHead(403);return res.end();}if(!fs.existsSync(p)||fs.statSync(p).isDirectory())p=path.join(root,'index.html');const ext=path.extname(p);res.setHeader('Content-Type',({'.js':'application/javascript','.css':'text/css','.html':'text/html','.svg':'image/svg+xml','.woff2':'font/woff2'})[ext]||'application/octet-stream');res.end(fs.readFileSync(p));}catch{res.writeHead(500);res.end();}});
const product=(stock)=>({id:18,slug:'chatgpt-plus',title:{'zh-CN':'ChatGPT Plus'},description:{'zh-CN':'库存回归测试'},content:{},price_amount:'120.00',fulfillment_type:'auto',purchase_type:'member',is_active:true,is_sold_out:stock===0,stock_status:stock===-1?'unlimited':stock===0?'out_of_stock':'in_stock',stock_display_mode:'exact',auto_stock_available:stock,images:[],min_purchase_quantity:1,max_purchase_quantity:10,skus:[{id:37,sku_code:'chatgpt-plus-ph-code',spec_values:{'zh-CN':'菲律宾'},price_amount:'120.00',is_active:true,stock_status:stock===-1?'unlimited':stock===0?'out_of_stock':'in_stock',stock_display_mode:'exact',auto_stock_available:stock,upstream_stock:stock,manual_stock_total:0}]});
const item=(stock,quantity=1)=>({productId:18,skuId:37,skuCode:'chatgpt-plus-ph-code',slug:'chatgpt-plus',title:{'zh-CN':'ChatGPT Plus'},priceAmount:'120.00',quantity,purchaseType:'member',fulfillmentType:'auto',skuAutoStockAvailable:stock,skuUpstreamStock:stock,skuStockStatus:stock===-1?'unlimited':stock===0?'out_of_stock':'in_stock',skuStockEnforced:true,skuStockDisplayMode:'exact',minPurchaseQuantity:1,maxPurchaseQuantity:10});
(async()=>{await new Promise(r=>server.listen(0,'127.0.0.1',r));const base='http://127.0.0.1:'+server.address().port;const browser=await chromium.launch({executablePath:process.env.MISE_BROWSER,headless:true});const results=[],errors=[],unexpected=[];
try{
 for(const theme of ['classic','atelier','vault']){
  let stock=-1;const context=await browser.newContext({viewport:{width:1280,height:1000},locale:'zh-CN'});
  await context.addInitScript(()=>{localStorage.setItem('locale','zh-CN');localStorage.setItem('user_token','synthetic-local-test-auth');localStorage.setItem('user_profile',JSON.stringify({id:1,nickname:'测试用户',email:'shopper@example.test'}));});
  await context.route('**/*',async route=>{const req=route.request(),url=new URL(req.url());if(url.origin!==base)return route.abort();if(!url.pathname.startsWith('/api/'))return route.continue();const p=url.pathname.replace('/api/v1','');let data=[];
   if(req.method()!=='GET'&&p!=='/orders/preview'){unexpected.push({path:p,method:req.method()});return route.fulfill({status:400,json:{status_code:400,msg:'Synthetic test blocks mutations',data:null}});}
   if(p==='/public/config')data={brand:{site_name:'单位圆测试'},currency:'CNY',storefront_template:theme,seo:{},nav:{},payment_channels:[]};
   else if(p==='/public/products/chatgpt-plus')data=product(stock);
   else if(p==='/public/products')data=[product(stock)];
   else if(p==='/public/direct-options')data={available:true,sku:'chatgpt-plus-ph-direct',fields:[]};
   else if(p==='/auth/me'||p==='/me')data={id:1,nickname:'测试用户',email:'shopper@example.test'};
   else if(p==='/me/team')data={owned_team:null,members:[],memberships:[],invitations:[],audit:[],requires_reauthentication:true};
   else if(p==='/wallet')data={balance:'10000.00'};
   else if(p==='/orders/preview'){const body=req.postDataJSON();const q=Number(body.items?.[0]?.quantity||1);data={currency:'CNY',total_amount:(120*q).toFixed(2),original_amount:(120*q).toFixed(2),discount_amount:'0.00',items:[{product_id:18,sku_id:37,quantity:q,unit_price:'120.00',total_price:(120*q).toFixed(2)}],payment_channels:[]};}
   return route.fulfill({json:{status_code:0,msg:'ok',data}});
  });
  const page=await context.newPage();page.on('pageerror',e=>errors.push({theme,error:e.message}));
  const cartRows=()=>page.evaluate(()=>JSON.parse(localStorage.getItem('cart_items')||'[]'));
  const waitStock=expected=>page.waitForFunction(expected=>JSON.parse(localStorage.getItem('cart_items')||'[]')[0]?.skuAutoStockAvailable===expected,expected);
  await page.goto(base+'/products/chatgpt-plus?sku=chatgpt-plus-ph-code',{waitUntil:'networkidle'});
  const add=page.locator('.mise-buy-actions button').first();assert.equal(await add.isEnabled(),true);
  await add.click();await page.waitForFunction(()=>JSON.parse(localStorage.getItem('cart_items')||'[]').length===1);assert.equal((await cartRows())[0].skuAutoStockAvailable,-1,'Unlimited stock must survive add-to-cart');results.push(theme+': detail add preserves unlimited');
  await page.goto(base+'/cart',{waitUntil:'networkidle'});await waitStock(-1);assert(!(await page.locator('body').innerText()).includes('已售罄'));assert.equal((await cartRows())[0].quantity,1);results.push(theme+': cart permits unlimited');
  await page.evaluate(()=>{const rows=JSON.parse(localStorage.getItem('cart_items'));rows[0].skuAutoStockAvailable=0;localStorage.setItem('cart_items',JSON.stringify(rows));});
  await page.reload({waitUntil:'networkidle'});await waitStock(-1);results.push(theme+': old zero snapshot refreshes to unlimited');
  await page.goto(base+'/products/chatgpt-plus?sku=chatgpt-plus-ph-code',{waitUntil:'networkidle'});await page.locator('.mise-buy-actions button').last().click();await page.waitForURL('**/checkout?mode=buynow');await page.getByRole('heading',{name:'订单结算',exact:true}).waitFor();await page.waitForLoadState('networkidle');await page.getByRole('button',{name:'提交订单并支付',exact:true}).waitFor();
  const checkoutText=await page.locator('body').innerText();assert(!/已售罄|库存不足|超过库存/.test(checkoutText),checkoutText);results.push(theme+': direct buy checkout permits unlimited');
  await page.screenshot({path:path.join(output,theme+'-checkout.png'),fullPage:true});
  stock=0;await page.goto(base+'/products/chatgpt-plus?sku=chatgpt-plus-ph-code',{waitUntil:'networkidle'});assert.equal(await page.locator('.mise-buy-actions button').last().isDisabled(),true);results.push(theme+': genuine zero blocks purchase');
  await page.evaluate(row=>localStorage.setItem('cart_items',JSON.stringify([row])),item(0));await page.goto(base+'/cart',{waitUntil:'networkidle'});await waitStock(0);assert(/售罄|无货|库存不足/.test(await page.locator('body').innerText()));results.push(theme+': genuine zero remains sold out in cart');
  stock=3;await page.evaluate(row=>localStorage.setItem('cart_items',JSON.stringify([row])),item(0));await page.reload({waitUntil:'networkidle'});await waitStock(3);assert.equal((await cartRows())[0].quantity,1);results.push(theme+': finite inventory refreshes correctly');
  await context.close();
 }
 assert.deepEqual(errors,[]);assert.deepEqual(unexpected,[]);
 const proof={passed:true,scenarios:results.length,results,errors,unexpected_mutations:unexpected,execution:'synthetic local API only',assets};fs.writeFileSync(path.join(output,'results.json'),JSON.stringify(proof,null,2));console.log(JSON.stringify({passed:true,scenarios:results.length,output}));
}finally{await browser.close();await new Promise(r=>server.close(r));}
})().catch(e=>{console.error(e);process.exitCode=1;server.close();});
