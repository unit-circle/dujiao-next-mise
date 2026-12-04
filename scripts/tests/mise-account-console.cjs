// Synthetic account/team browser regression. Every API and all external requests
// are intercepted; only local compiled/dev assets are read from the preview.
const { chromium } = require(process.env.MISE_PLAYWRIGHT)
const assert = require('node:assert/strict')
const fs = require('node:fs'), path = require('node:path')
const base = process.env.MISE_PREVIEW || 'http://127.0.0.1:15173'
const output = process.env.MISE_QA_OUTPUT
if (!output || !['127.0.0.1', 'localhost'].includes(new URL(base).hostname)) throw new Error('Local preview/output required')
fs.mkdirSync(output, { recursive: true })
const L = JSON.parse(fs.readFileSync(path.resolve(__dirname, '../../frontend/user/src/i18n/locales/zh-CN.json'), 'utf8'))
const checks = [], errors = [], blocked = [], mutations = []
let page
const profile = { id:101, nickname:'合成测试账户', email:'buyer@example.test', email_verified_at:'2026-12-01T00:00:00Z', email_change_mode:'change_with_old_and_new', locale:'zh-CN', has_password:true }
const now = '2026-12-03T01:00:00Z', later='2099-12-03T01:00:00Z'
const member = { id:601,team_id:5,user_id:102,email:'member@example.test',status:'active',can_purchase:true,spend_limit:'100.00',used_amount:'20.00',remaining_amount:'80.00',currency:'CNY',version:1,invitation_id:'synthetic',invitation_expires_at:later,accepted_at:now,team_name:'测试团队',owner_id:101 }
const session = id => ({id,current:id==='current',device_label:id==='current'?'本机 Chrome':'另一台 Firefox',auth_method:'passkey',created_at:now,last_seen_at:now,authenticated_at:now,expires_at:later,ip_address:'192.0.2.1',user_agent:''})
async function setup(browser, template, reauth=false) {
 const context=await browser.newContext({viewport:{width:1440,height:1050},locale:'zh-CN'})
 const state={profile:{...profile},sessions:[session('current'),session('other')],members:[{...member}],requiresReauth:reauth,passkeyName:'测试通行密钥',claimed:0,ownerWalletReads:0,personalWalletReads:0}
 await context.addInitScript(({template,profile})=>{localStorage.setItem('locale','zh-CN');localStorage.setItem('dj-storefront-template',template);localStorage.setItem('user_token','synthetic-account-console-token');localStorage.setItem('user_profile',JSON.stringify(profile))},{template,profile})
 await context.route('**/*',async route=>{
  const request=route.request(), url=new URL(request.url()), method=request.method()
  if(url.origin!==new URL(base).origin)return route.abort()
  if(!url.pathname.startsWith('/api/'))return route.continue()
  const p=url.pathname.replace('/api/v1','');let data=[],pagination
  const body=()=>request.postDataJSON()||{}
  if(method!=='GET')mutations.push(`${method} ${p}`)
  if(p==='/public/config')data={brand:{site_name:'单位圆商店'},currency:'CNY',storefront_template:template,registration_enabled:true,email_verification_enabled:true,passkey_enabled:true,seo:{},scripts:[],captcha:{provider:'none',scenes:{}},nav_config:{builtin:{blog:true,about:true,notice:true},custom_items:[]}}
  else if(p==='/me'||p==='/auth/me')data=state.profile
  else if(p==='/me/profile'&&method==='PUT'){state.profile={...state.profile,...body()};data=state.profile}
  else if(p==='/me/team'&&method==='GET')data={owned_team:{id:5,owner_id:101,name:'测试团队'},members:state.members,memberships:[{...member,id:701,team_id:9,user_id:101,owner_id:303,team_name:'共享主钱包'}],invitations:[],audit:[],requires_reauthentication:state.requiresReauth}
  else if(p==='/me/team/members'&&method==='POST'){const b=body();assert.equal(b.email,'invited@example.test');data={...member,id:602,user_id:103,email:b.email,spend_limit:b.spend_limit,can_purchase:b.can_purchase,status:'invited',accepted_at:null,used_amount:'0.00',remaining_amount:b.spend_limit};state.members.push(data)}
  else if(p==='/me/team/members/601'&&method==='PATCH'){assert.equal(body().version,1);state.members[0]={...state.members[0],spend_limit:body().spend_limit,remaining_amount:(Number(body().spend_limit)-20).toFixed(2),can_purchase:body().can_purchase,status:body().enabled?'active':'disabled',version:2};data=state.members[0]}
  else if(p==='/me/team/wallet'||p.startsWith('/me/team/order-wallet/')){state.ownerWalletReads++;data={balance:'88.00',available_balance:'88.00',currency:'CNY'}}
  else if(p==='/wallet'){state.personalWalletReads++;data={balance:'125.50',available_balance:'125.50',total_balance:'125.50',currency:'CNY'}}
  else if(p==='/wallet/balance-alert')data={enabled:false,threshold:'20.00',last_sent_at:null}
  else if(p==='/me/wallet/commission-transfer')data={available_amount:'0.00'}
  else if(p==='/me/guest-orders')data={email:profile.email,claimable_orders:state.claimed?0:1,guest_wallet_supported:true,claimable_balance:state.claimed?'0.00':'5.00'}
  else if(p==='/me/guest-orders/send-code'&&method==='POST'){assert.equal(body().email,profile.email);data={}}
  else if(p==='/me/guest-orders/claim'&&method==='POST'){assert.equal(body().code,'012345');state.claimed++;data={claimed_orders:1,transferred_amount:'5.00'}}
  else if(p==='/me/sessions'&&method==='GET')data={items:state.sessions}
  else if(p==='/me/sessions/other'&&method==='DELETE'){state.sessions=state.sessions.filter(s=>s.id!=='other');data={revoked:true,current:false}}
  else if(p==='/me/sessions/revoke-all'&&method==='POST')data={revoked:true,current:true}
  else if(p==='/auth/logout'&&method==='POST')data={revoked:true,current:true}
  else if(p==='/me/passkeys'&&method==='GET')data={items:[{id:'synthetic-key',name:state.passkeyName,created_at:now}],requires_reauth:false}
  else if(p==='/me/passkeys/synthetic-key'&&method==='PATCH'){state.passkeyName=body().name;data={}}
  else if(p==='/me/password'&&method==='PUT'){assert.equal(typeof body().old_password,'string');return route.fulfill({status:400,json:{status_code:400,msg:'合成测试：原密码不匹配',data:null}})}
  else if(p==='/me/2fa/setup'&&method==='POST')return route.fulfill({status:400,json:{status_code:400,msg:'合成测试：验证器设置失败',data:null}})
  else if(p==='/me/2fa/status')data={enabled:false}
  else if(p==='/me/google'||p==='/me/telegram')data={bound:false}
  else if(p==='/me/login-logs')data=[]
  else if(p==='/me/email/send-verify-code'&&method==='POST'){await new Promise(r=>setTimeout(r,250));data={}}
  else if(p==='/orders'){data=[{id:201,order_no:'QA-UNCHANGED-ORDER',status:'completed',total_amount:'120.00',currency:'CNY',created_at:now,items:[],children:[]}];pagination={page:1,page_size:20,total:1,total_page:1}}
  else if(p==='/orders/TEAM-PENDING')data={id:401,order_no:'TEAM-PENDING',account_team_id:9,status:'pending_payment',total_amount:'60.00',currency:'CNY',created_at:now,expires_at:later,items:[],children:[],wallet_paid_amount:'0.00'}
  else if(p==='/orders/stats')data={by_status:{completed:1}}
  else if(p==='/payments/latest')data=null
  else if(p==='/order/payment-channels'&&method==='POST')data=[]
  else if(p==='/wallet/transactions'||p==='/wallet/recharges'||p==='/affiliate/commissions'||p==='/affiliate/withdraws'){data=[];pagination={page:1,page_size:20,total:0,total_page:0}}
  else if(p==='/affiliate/dashboard')data={status:'active',available_commission:'0.00'}
  else if(p==='/wallet/payment-channels'&&method==='POST')data=[]
  else if(method!=='GET'){blocked.push(`${method} ${p}`);return route.fulfill({status:400,json:{status_code:400,msg:'Blocked by synthetic test',data:null}})}
  return route.fulfill({json:{status_code:0,msg:'ok',data,...(pagination?{pagination}:{})}})
 })
 page=await context.newPage();page.on('pageerror',e=>errors.push(`${template}: ${e.message}`))
 return {context,page,state}
}
async function width(page,label){const dims=await page.evaluate(()=>[innerWidth,document.documentElement.scrollWidth]);assert.ok(dims[1]<=dims[0]+1,`${label} overflow: ${dims}`)}
async function nav(page,section){await page.locator(`[data-account-section="${section}"]`).click()}
async function run(browser,template){
 const {context,page,state}=await setup(browser,template)
 await page.goto(`${base}/me`);await page.getByTestId('overview-balance').getByText('125.50',{exact:true}).waitFor();assert.equal(new URL(page.url()).pathname,'/me')
 assert.equal(await page.locator('[data-account-section]').count(),10)
 await width(page,`${template} overview`);await page.screenshot({path:path.join(output,`${template}-overview.png`),fullPage:true})
 if(template==='classic'){await page.getByRole('button',{name:L.navbar.personalCenter,exact:true}).click();await page.getByTestId('account-menu').getByRole('link',{name:L.accountConsole.settings,exact:true}).waitFor();await page.keyboard.press('Escape')}else{await page.getByRole('link',{name:L.navbar.personalCenter,exact:true}).first().click();await page.getByTestId('account-sidebar').waitFor()}
 const guest=page.locator('.guest-claim');await guest.getByText(L.accountConsole.guest.balance.replace('{amount}','5.00').replace('{currency}','CNY'),{exact:true}).waitFor();await guest.getByRole('button',{name:L.accountConsole.guest.sendCode,exact:true}).click();await guest.locator('input[autocomplete="one-time-code"]').fill('012345');await guest.getByRole('button',{name:L.accountConsole.guest.claim,exact:true}).click();await page.waitForFunction(()=>document.querySelector('.guest-claim input[autocomplete="one-time-code"]')?.value==='');assert.equal(state.claimed,1);await guest.getByRole('status').filter({hasText:'5.00'}).waitFor()
 await nav(page,'orders');await page.locator('.account-order-table').getByText('QA-UNCHANGED-ORDER').waitFor();assert.match(await page.locator('.account-order-table').innerText(),/120\.00 CNY/)
 await nav(page,'security');await page.locator('[data-security-section="profile"]').waitFor();assert.equal(await page.locator('details[data-security-section]').count(),0);assert.equal(await page.getByTestId('account-phone').getByRole('button').count(),0)
 await page.locator('#account-nickname').fill('更新合成昵称');await page.locator('.account-profile-form').getByRole('button',{name:L.personalCenter.profile.save,exact:true}).click();await page.getByText(L.personalCenter.profile.saveSuccess,{exact:true}).waitFor();assert.equal(state.profile.nickname,'更新合成昵称')
 const pk=page.getByTestId('passkey-section');await pk.getByRole('button',{name:L.passkey.rename,exact:true}).click();await pk.getByLabel(L.passkey.name,{exact:true}).first().fill('重命名测试密钥');await pk.getByRole('button',{name:L.passkey.save,exact:true}).click();await pk.getByText('重命名测试密钥',{exact:true}).waitFor()
 const oldCode=page.getByLabel(L.personalCenter.security.oldCodeLabel,{exact:true});const oldField=page.locator('.verification-code-field').filter({has:oldCode});await oldField.getByRole('button').click();await oldField.getByText(L.auth.codeDelivery.sent,{exact:true}).waitFor();assert.ok(await oldField.getByRole('button').isDisabled())
 const password=page.locator('[data-security-section="password"]');assert.equal(await password.locator('input[type="password"]').count(),3)
 await password.locator('input[type="password"]').nth(0).fill('synthetic-old-password');await password.locator('input[type="password"]').nth(1).fill('synthetic-new-password');await password.locator('input[type="password"]').nth(2).fill('synthetic-new-password');await password.getByRole('button',{name:L.personalCenter.security.changePassword,exact:true}).click();await page.getByText('合成测试：原密码不匹配',{exact:true}).waitFor();assert.notEqual(await page.evaluate(()=>localStorage.getItem('user_token')),null)
 const totp=page.locator('[data-security-section="totp"]');await totp.getByRole('button',{name:L.personalCenter.security.twofa.startSetup,exact:true}).click();await totp.getByText('合成测试：验证器设置失败',{exact:true}).waitFor();assert.equal(await totp.getByRole('button',{name:L.personalCenter.security.twofa.startSetup,exact:true}).isDisabled(),false)
 await page.locator('[data-session-id="other"]').getByRole('button').click();await page.getByRole('alertdialog').getByRole('button',{name:L.accountConsole.revokeSession,exact:true}).click();await page.waitForFunction(()=>document.querySelectorAll('[data-session-id]').length===1);assert.equal(state.sessions.length,1);await page.getByRole('alertdialog').waitFor({state:'hidden'});await page.evaluate(()=>scrollTo(0,0))
 await width(page,`${template} settings`);await page.screenshot({path:path.join(output,`${template}-settings.png`),fullPage:true})
 await nav(page,'team');await page.getByTestId('team-panel').getByText('member@example.test',{exact:true}).waitFor()
 await page.locator('[data-member-id="601"]').getByRole('button',{name:L.accountConsole.editMember,exact:true}).click();const edit=page.locator('[data-member-id="601"] form');await edit.locator('input[inputmode="decimal"]').fill('150.00');await edit.getByRole('button',{name:L.passkey.save,exact:true}).click();await page.waitForFunction(()=>document.querySelector('[data-member-id="601"]')?.textContent.includes('150.00'));assert.equal(state.members[0].spend_limit,'150.00')
 await page.getByTestId('team-panel').getByRole('button',{name:L.accountConsole.inviteMember,exact:true}).click();const invite=page.getByTestId('team-panel').locator('form').first();await invite.locator('input[type="email"]').fill('invited@example.test');await invite.locator('input[inputmode="decimal"]').fill('20.00');await invite.getByRole('button',{name:L.accountConsole.inviteMember,exact:true}).click();await page.getByText('invited@example.test',{exact:true}).waitFor()
 await page.getByTestId('team-panel').getByRole('button',{name:L.accountConsole.selectTeam,exact:true}).click();await nav(page,'overview');await page.getByTestId('overview-balance').getByText('88.00',{exact:true}).waitFor();assert.ok(state.ownerWalletReads>0);assert.equal(await page.locator('.guest-claim').count(),0)
 await page.getByTestId('account-sidebar').locator('select').selectOption('0');await page.getByTestId('overview-balance').getByText('125.50',{exact:true}).waitFor()
 for(const w of [390,320]){await page.setViewportSize({width:w,height:844});for(const section of ['overview','security','team']){await nav(page,section);await width(page,`${template}/${section}/${w}`)}await page.evaluate(()=>scrollTo(0,0));await page.screenshot({path:path.join(output,`${template}-team-mobile-${w}.png`),fullPage:true})}
 // A restored team order must use its server marker, despite personal workspace.
 await page.goto(`${base}/pay?order_no=TEAM-PENDING`);await page.getByText(/88\.00/).first().waitFor();assert.ok(state.ownerWalletReads>=2);assert.equal(await page.locator('.payment-channel-selector').count(),0)
 await page.goto(`${base}/me/security`);await page.getByTestId('revoke-all-sessions').click();await page.getByRole('alertdialog').getByRole('button',{name:L.accountConsole.revokeAll,exact:true}).click();await page.waitForURL('**/auth/login');assert.equal(await page.evaluate(()=>localStorage.getItem('user_token')),null)
 checks.push({template,overview:true,profile:true,passkeyRename:true,passwordFailure:true,totpFailure:true,emailCode:true,sessions:true,teamPolicy:true,teamInvite:true,ownerWalletRestore:true,guestClaim:true,mobileWidths:[390,320]});await context.close()
}
;(async()=>{const browser=await chromium.launch({executablePath:process.env.MISE_BROWSER,headless:true});try{for(const template of ['classic','vault','atelier'])await run(browser,template);const ctx=await setup(browser,'classic',true);await ctx.page.goto(`${base}/me/team`);await ctx.page.getByText(L.accountConsole.teamReauthHint,{exact:true}).waitFor();assert.ok(await ctx.page.getByRole('button',{name:L.accountConsole.inviteMember,exact:true}).isDisabled());await ctx.page.getByRole('button',{name:L.accountConsole.verifyIdentity,exact:true}).click();await ctx.page.waitForURL('**/auth/login?redirect=*');assert.equal(new URL(ctx.page.url()).searchParams.get('redirect'),'/me/team');await ctx.context.close();assert.deepEqual(errors,[]);assert.deepEqual(blocked,[]);fs.writeFileSync(path.join(output,'results.json'),JSON.stringify({passed:true,checks,reauthRedirect:true,errors,blocked,mutations},null,2));console.log(JSON.stringify({passed:true,checks:checks.length,output}))}catch(error){if(page&&!page.isClosed())await page.screenshot({path:path.join(output,'failure.png'),fullPage:true}).catch(()=>{});fs.writeFileSync(path.join(output,'results.json'),JSON.stringify({passed:false,checks,errors,blocked,error:String(error.stack||error)},null,2));throw error}finally{await browser.close()}})().catch(error=>{console.error(error);process.exitCode=1})
