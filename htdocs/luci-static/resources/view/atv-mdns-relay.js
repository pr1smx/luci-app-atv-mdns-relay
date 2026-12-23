'use strict';
'require form';
'require fs';
'require poll';
'require rpc';
'require uci';
'require view';

const callServiceList = rpc.declare({
	object: 'service',
	method: 'list',
	params: ['name'],
	expect: { '': {} }
});

function getServiceStatus() {
	return L.resolveDefault(callServiceList('atv-mdns-relay'), {}).then(function(res) {
		let isRunning = false;
		let pid = null;
		try {
			const instances = res['atv-mdns-relay']['instances'];
			const inst = instances['atv-mdns-relay'] || instances['relay'];
			if (inst) {
				isRunning = !!inst.running;
				pid = inst.pid || null;
			}
		} catch (e) {}
		return { running: isRunning, pid: pid };
	});
}

function renderStatus(status, mode, peer) {
	const modeLabel = mode === 'source' ? '发送端' : '接收端';
	if (status.running) {
		const extra = [modeLabel];
		if (status.pid)
			extra.push('PID ' + status.pid);
		if (peer)
			extra.push('对端 ' + peer);
		return '<em><span style="color:green"><strong>Apple TV 跨网发现 运行中</strong></span></em>' +
			' <span style="color:#666">（' + extra.join(' · ') + '）</span>';
	}
	return '<em><span style="color:red"><strong>Apple TV 跨网发现 未运行</strong></span></em>';
}

function fetchLogs() {
	return L.resolveDefault(fs.exec('/sbin/logread', ['-e', 'atv-mdns-relay']), { code: -1, stdout: '' })
		.then(function(res) {
			const text = (res && res.stdout) ? res.stdout.trim() : '';
			if (!text)
				return '暂无日志';
			const lines = text.split('\n');
			return lines.slice(-30).join('\n');
		});
}

return view.extend({
	load() {
		return Promise.all([uci.load('atv-mdns-relay')]);
	},

	render(data) {
		let m, s, o;
		const currentMode = uci.get(data[0], 'main', 'mode') || 'client';
		const currentPeer = uci.get(data[0], 'main', 'peer') || '';

		m = new form.Map(
			'atv-mdns-relay',
			'Apple TV 跨网发现',
			'通过 WireGuard 隧道跨网段转发 Apple TV 的 mDNS 广播，实现异地遥控器（Companion）和 AirPlay 投屏发现。保存并应用后会自动重载服务。'
		);

		s = m.section(form.TypedSection);
		s.anonymous = true;
		s.render = function() {
			poll.add(function() {
				return getServiceStatus().then(function(st) {
					const el = document.getElementById('service_status');
					if (el)
						el.innerHTML = renderStatus(st, currentMode, currentPeer);
				});
			});
			return E('div', { class: 'cbi-section', id: 'status_bar' }, [
				E('p', { id: 'service_status' }, '正在获取状态...')
			]);
		};

		s = m.section(form.NamedSection, 'main', 'atv-mdns-relay', '基本设置');

		o = s.option(form.Flag, 'enabled', '启用');
		o.default = o.disabled;
		o.rmempty = false;

		o = s.option(form.ListValue, 'mode', '运行模式');
		o.value('source', '发送端（Apple TV 所在路由器）');
		o.value('client', '接收端（iPhone / iPad 所在路由器）');
		o.default = 'client';
		o.rmempty = false;

		o = s.option(form.Value, 'iface', '局域网接口');
		o.default = 'br-lan';
		o.placeholder = 'br-lan';
		o.rmempty = false;

		o = s.option(
			form.Value,
			'target',
			'Apple TV IPv4 地址',
			'仅转发该设备的 mDNS 响应，建议在 DHCP 中为 Apple TV 绑定静态 IP。'
		);
		o.depends('mode', 'source');
		o.datatype = 'ip4addr';
		o.placeholder = '192.168.1.100';

		o = s.option(form.Value, 'tunnel_port', '隧道监听端口');
		o.datatype = 'port';
		o.default = '5354';
		o.placeholder = '5354';
		o.rmempty = false;

		o = s.option(
			form.Value,
			'peer',
			'对端 WireGuard 地址',
			'请填写对端路由器在 WireGuard 隧道中的 IP 和端口（例如 10.0.0.3:5354 或 10.0.0.2:5354），不要填写 192.168.x.1。'
		);
		o.datatype = 'ipaddrport(1)';
		o.placeholder = '10.0.0.3:5354';
		o.rmempty = false;

		o = s.option(
			form.Value,
			'services',
			'转发服务关键词',
			'接收端仅转发包含这些关键词的 mDNS 查询（多个用英文逗号分隔）。'
		);
		o.depends('mode', 'client');
		o.default = '_companion-link,_mediaremotetv,_airplay,_raop,_appletv,_touch-able,_services._dns-sd';

		o = s.option(
			form.Flag,
			'verbose',
			'详细调试日志',
			'开启后会在系统日志中记录每一条转发的 mDNS 数据包。排查完成后建议关闭。'
		);
		o.default = o.disabled;
		o.rmempty = false;

		s = m.section(form.TypedSection, 'atv-mdns-relay', '运行日志');
		s.anonymous = true;
		s.render = function() {
			const logEl = E('pre', {
				id: 'atv_log_box',
				style: 'max-height:280px;overflow:auto;background:#f7f7f7;color:#222;padding:10px;border:1px solid #ddd;border-radius:4px;font-size:12px;line-height:1.45;white-space:pre-wrap;'
			}, '正在加载日志...');

			const refresh = function() {
				return fetchLogs().then(function(text) {
					logEl.textContent = text;
					logEl.scrollTop = logEl.scrollHeight;
				});
			};

			refresh();

			const btn = E('button', {
				class: 'btn cbi-button cbi-button-neutral',
				style: 'margin-bottom:8px;',
				click: function(ev) {
					ev.preventDefault();
					logEl.textContent = '正在刷新...';
					refresh();
				}
			}, '刷新日志');

			return E('div', { class: 'cbi-section' }, [
				E('h3', {}, '运行日志'),
				btn,
				logEl
			]);
		};

		return m.render();
	}
});
