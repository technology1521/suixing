const address = document.querySelector('#site')
address.textContent = location.origin
const copy = document.querySelector('#copy')
copy.addEventListener('click', async () => {
  try {
    await navigator.clipboard.writeText(location.origin)
    copy.textContent = '已复制'
  } catch {
    getSelection().selectAllChildren(address)
    copy.textContent = '请手动复制'
  }
})
const apk = document.querySelector('.apk')
fetch(apk.href, {method:'HEAD',redirect:'error',credentials:'omit'}).then(response => {
  if (response.ok && response.headers.get('Content-Type') === 'application/vnd.android.package-archive') {
    apk.hidden = false
    document.querySelector('#version').hidden = false
  }
}).catch(() => {})
