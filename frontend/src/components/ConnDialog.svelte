<script lang="ts">
  // 连接编辑对话框（F-C01/C02/C03/C09/C11）。
  import { t } from '../i18n/zh-cn';
  import { api, errText } from '../lib/api';
  import { toast } from '../stores/app.svelte';
  import { refreshConns } from '../stores/conn.svelte';
  import type { ConnView, SSHConfig, TestResult } from '../lib/types';

  const i = $derived(t());

  let { conn = null, onSaved, onCancel }: {
    conn: ConnView | null;
    onSaved: () => void;
    onCancel: () => void;
  } = $props();

  const emptySSH = (): SSHConfig => ({
    enabled: false, host: '', port: 22, user: 'root', authType: 'password',
    privateKeyPath: '', hasPassword: false, hasPassphrase: false,
  });

  let form = $state({
    name: conn?.name ?? '',
    group: conn?.group ?? '',
    color: conn?.color ?? '',
    host: conn?.host ?? 'localhost',
    port: conn?.port ?? 5432,
    database: conn?.database ?? 'postgres',
    user: conn?.user ?? 'postgres',
    password: '',
    savePassword: conn?.savePassword ?? false,
    sslMode: conn?.sslMode ?? 'disable',
    sslCert: conn?.sslCert ?? '',
    sslKey: conn?.sslKey ?? '',
    sslRootCert: conn?.sslRootCert ?? '',
    ssh: { ...(conn?.ssh ?? emptySSH()) },
    poolSize: conn?.poolSize ?? 10,
    connectTimeoutSecs: conn?.connectTimeoutSecs ?? 10,
    queryTimeoutSecs: conn?.queryTimeoutSecs ?? 0,
    comment: conn?.comment ?? '',
  });

  let sshPassword = $state('');
  let sshPassphrase = $state('');

  let testing = $state(false);
  let testResult = $state<TestResult | null>(null);
  let saving = $state(false);
  let advanced = $state(false);

  const colors = [
    ['', '无'], ['red', '红'], ['orange', '橙'], ['yellow', '黄'], ['green', '绿'],
    ['cyan', '青'], ['blue', '蓝'], ['purple', '紫'], ['gray', '灰'],
  ];

  // 已有分组供选择/输入。
  let existingGroups = $state<string[]>([]);
  void api.groups().then((g) => (existingGroups = g));

  function validate(): string | null {
    if (!form.name.trim()) return i.conn.needName;
    if (!form.host.trim()) return i.conn.needHost;
    if (!form.database.trim()) return i.conn.needDatabase;
    if (!form.port || form.port < 1 || form.port > 65535) return '端口不合法';
    if (form.ssh.enabled && !form.ssh.host.trim()) return 'SSH 主机不能为空';
    return null;
  }

  async function save() {
    const err = validate();
    if (err) {
      toast('error', err);
      return;
    }
    saving = true;
    try {
      await api.saveConn({
        id: conn?.id,
        name: form.name.trim(),
        group: form.group.trim(),
        color: form.color,
        host: form.host.trim(),
        port: form.port,
        database: form.database.trim(),
        user: form.user.trim(),
        password: form.password,
        savePassword: form.savePassword,
        sslMode: form.sslMode,
        sslCert: form.sslCert,
        sslKey: form.sslKey,
        sslRootCert: form.sslRootCert,
        ssh: form.ssh,
        sshCredentials: { password: sshPassword, passphrase: sshPassphrase },
        poolSize: form.poolSize,
        connectTimeoutSecs: form.connectTimeoutSecs,
        queryTimeoutSecs: form.queryTimeoutSecs,
        comment: form.comment,
      });
      await refreshConns();
      onSaved();
    } catch (e) {
      toast('error', errText(e), 6000);
    } finally {
      saving = false;
    }
  }

  async function test() {
    const err = validate();
    if (err) {
      toast('error', err);
      return;
    }
    testing = true;
    testResult = null;
    try {
      const input = {
        id: conn?.id,
        name: form.name.trim(),
        group: form.group.trim(),
        color: form.color,
        host: form.host.trim(),
        port: form.port,
        database: form.database.trim(),
        user: form.user.trim(),
        password: form.password,
        savePassword: form.savePassword,
        sslMode: form.sslMode,
        sslCert: form.sslCert,
        sslKey: form.sslKey,
        sslRootCert: form.sslRootCert,
        ssh: form.ssh,
        sshCredentials: { password: sshPassword, passphrase: sshPassphrase },
        poolSize: form.poolSize,
        connectTimeoutSecs: form.connectTimeoutSecs,
        queryTimeoutSecs: form.queryTimeoutSecs,
        comment: form.comment,
      };
      testResult = await api.testConn(input);
    } catch (e) {
      testResult = { success: false, latencyMs: 0 };
      console.error(errText(e));
    } finally {
      testing = false;
    }
  }

  const kindText = (r: TestResult) => {
    if (!r) return '';
    if (r.success) return `${i.conn.testOk} · ${r.serverVersion ?? ''} · ${i.conn.latency} ${r.latencyMs}ms`;
    if (!r.error) return i.conn.testFail;
    const kind = r.error.kind;
    const label =
      kind === 'auth' ? i.conn.authFailed
      : kind === 'network' || kind === 'timeout' ? i.conn.networkError
      : kind === 'ssl' ? i.conn.sslError
      : i.conn.otherError;
    return `${label}\n${r.error.message}`;
  };
</script>

<div class="dialog-mask">
  <div class="dialog" style="width: 620px">
    <div class="dialog-head">
      {conn ? i.conn.editConn : i.conn.newConn}
    </div>
    <div class="dialog-body">
      <div class="form-grid">
        <label>{i.conn.name} *</label>
        <input bind:value={form.name} placeholder="例如：生产环境-主库" />

        <label>{i.conn.group}</label>
        <input bind:value={form.group} placeholder="可选；如：生产环境" list="group-list" />
        <datalist id="group-list">
          {#each existingGroups as g}
            <option value={g} />
          {/each}
        </datalist>

        <label>{i.conn.color}</label>
        <select bind:value={form.color}>
          {#each colors as [v, label]}
            <option value={v}>{label}</option>
          {/each}
        </select>

        <label>{i.conn.host} *</label>
        <input bind:value={form.host} placeholder="127.0.0.1" />

        <label>{i.conn.port}</label>
        <input type="number" bind:value={form.port} />

        <label>{i.conn.database} *</label>
        <input bind:value={form.database} placeholder="postgres" />

        <label>{i.conn.user}</label>
        <input bind:value={form.user} />

        <label>{i.conn.password}</label>
        <div style="display:flex; gap:8px; align-items:center">
          <input type="password" bind:value={form.password}
            placeholder={conn?.hasCredential ? '（已保存，留空保持不变）' : ''} style="flex:1" />
          <label style="display:flex; gap:4px; align-items:center; white-space:nowrap">
            <input type="checkbox" bind:checked={form.savePassword} /> {i.conn.savePassword}
          </label>
        </div>

        <label>{i.conn.sslMode}</label>
        <select bind:value={form.sslMode}>
          <option value="disable">{i.conn.sslModeDisable}</option>
          <option value="require">{i.conn.sslModeRequire}</option>
          <option value="verify-ca">{i.conn.sslModeVerifyCa}</option>
          <option value="verify-full">{i.conn.sslModeVerifyFull}</option>
        </select>

        {#if form.sslMode !== 'disable'}
          <label>{i.conn.sslCert}</label>
          <input bind:value={form.sslCert} placeholder="可选，证书路径" />
          <label>{i.conn.sslKey}</label>
          <input bind:value={form.sslKey} placeholder="可选，私钥路径" />
          <label>{i.conn.sslRootCert}</label>
          <input bind:value={form.sslRootCert} placeholder="verify-* 模式建议填写" />
        {/if}

        <label class="full">
          <input type="checkbox" bind:checked={form.ssh.enabled} style="margin-right:6px" />
          {i.conn.ssh}
        </label>

        {#if form.ssh.enabled}
          <label>{i.conn.sshHost}</label>
          <input bind:value={form.ssh.host} placeholder="跳板机地址" />
          <label>{i.conn.sshPort}</label>
          <input type="number" bind:value={form.ssh.port} />
          <label>{i.conn.sshUser}</label>
          <input bind:value={form.ssh.user} />
          <label>{i.conn.sshAuthType}</label>
          <select bind:value={form.ssh.authType}>
            <option value="password">密码</option>
            <option value="key">私钥</option>
          </select>
          {#if form.ssh.authType === 'password'}
            <label>{i.conn.sshPassword}</label>
            <input type="password" bind:value={sshPassword}
              placeholder={form.ssh.hasPassword ? '（已保存，留空保持不变）' : ''} />
          {:else}
            <label>{i.conn.sshKey}</label>
            <input bind:value={form.ssh.privateKeyPath} placeholder="C:\Users\you\.ssh\id_rsa" />
            <label>{i.conn.sshPassphrase}</label>
            <input type="password" bind:value={sshPassphrase}
              placeholder={form.ssh.hasPassphrase ? '（已保存，留空保持不变）' : ''} />
          {/if}
          <div class="full text-warn" style="font-size:11px">{i.conn.sshInsecureNote}</div>
        {/if}

        <label class="full">
          <input type="checkbox" bind:checked={advanced} style="margin-right:6px" />
          高级选项
        </label>

        {#if advanced}
          <label>{i.conn.poolSize}</label>
          <input type="number" bind:value={form.poolSize} min="1" max="100" />
          <label>{i.conn.connectTimeout}</label>
          <input type="number" bind:value={form.connectTimeoutSecs} min="1" max="120" />
          <label>{i.conn.queryTimeout}</label>
          <input type="number" bind:value={form.queryTimeoutSecs} min="0" max="86400" />
          <label>{i.conn.comment}</label>
          <input bind:value={form.comment} placeholder="可选备注" />
        {/if}
      </div>

      {#if testResult}
        <div class="test-result" class:ok={testResult.success} class:fail={!testResult.success}>
          {kindText(testResult)}
        </div>
      {/if}
    </div>
    <div class="dialog-foot">
      <span style="margin-right:auto" />
      <button onclick={test} disabled={testing}>{testing ? i.conn.testing : i.conn.test}</button>
      <button onclick={onCancel}>{i.conn.cancel}</button>
      <button class="primary" onclick={save} disabled={saving}>{i.conn.save}</button>
    </div>
  </div>
</div>

<style>
  .test-result {
    margin-top: 12px;
    padding: 8px 12px;
    border-radius: 6px;
    font-size: 12px;
  }
  .test-result.ok {
    background: var(--ok-soft);
    color: var(--ok);
  }
  .test-result.fail {
    background: var(--danger-soft);
    color: var(--danger);
  }
</style>
