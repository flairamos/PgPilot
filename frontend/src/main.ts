import { mount } from 'svelte'
import './app.css'
import App from './App.svelte'
import { initApp, watchEvents } from './stores/app.svelte'
import { watchConnStatus } from './stores/conn.svelte'
import { initShortcuts, restoreDrafts } from './stores/tabs.svelte'

watchEvents()
watchConnStatus()
initShortcuts()
void initApp().then(() => restoreDrafts())


const app = mount(App, { target: document.getElementById('app')! })

export default app
