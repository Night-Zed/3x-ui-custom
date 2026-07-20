<script setup>
import { computed, onMounted, reactive, ref } from 'vue';
import { Modal } from 'ant-design-vue';
import { HttpUtil } from '@/utils';

const props = defineProps({ templateSettings: { type: Object, default: null }, hasUnsavedChanges: { type: Boolean, default: false } });
const emit = defineEmits(['refresh']);
const cfg = ref({ node: null, manual: { enabled: false, ruleIndexes: [] }, auto: { enabled: false, ruleIndexes: [], outboundTags: [], interval: 30 }, records: [] });
const nodeOpen = ref(false); const recordsOpen = ref(false);
const node = reactive({ tag: '' });
const rules = computed(() => (props.templateSettings?.routing?.rules || []).slice(3).map((rule, index) => ({ value: index + 3, label: `#${index + 4}  ${rule?.outboundTag || '(无出站)'}` })));
const allOutbounds = computed(() => (props.templateSettings?.outbounds || []).filter((o) => o?.tag && o.tag !== 'direct' && o.tag !== 'blocked'));
const outbounds = computed(() => allOutbounds.value.filter((o) => o.tag !== cfg.value.node?.tag).map((o) => ({ value: o.tag, label: o.tag })));
const fallbackOptions = computed(() => allOutbounds.value.filter((o) => o.protocol === 'shadowsocks').map((o) => ({ value: o.tag, label: o.tag })));
async function load() { const msg = await HttpUtil.post('/panel/xray/disaster'); if (msg?.success) cfg.value = msg.obj; }
function openNode() { node.tag = cfg.value.node?.tag || ''; nodeOpen.value = true; }
function ensureXraySaved() { if (!props.hasUnsavedChanges) return true; Modal.warning({ title: '请先保存 Xray 设置', content: '容灾配置只能引用已经保存的出站和路由规则。' }); return false; }
async function saveNode() { if (!ensureXraySaved()) return; const selected = allOutbounds.value.find((o) => o.tag === node.tag); if (!selected) return; const msg = await HttpUtil.post('/panel/xray/disaster/node', { node: JSON.stringify(selected) }); if (msg?.success) { nodeOpen.value = false; await load(); emit('refresh'); } }
async function saveMode(kind) { if (!ensureXraySaved()) return; const mode = cfg.value[kind]; const msg = await HttpUtil.post('/panel/xray/disaster/mode', { kind, ruleIndexes: JSON.stringify(mode.ruleIndexes || []), outboundTags: JSON.stringify(mode.outboundTags || []), interval: String(mode.interval || 30) }); if (msg?.success) await load(); }
async function toggle(kind, enabled) { if (!ensureXraySaved()) return; if (enabled && !cfg.value.node) { Modal.warning({ title: '请先添加容灾节点' }); return; } if (enabled && cfg.value[kind === 'manual' ? 'auto' : 'manual'].enabled) { Modal.warning({ title: '请先关闭另一种容灾模式' }); return; } const msg = await HttpUtil.post('/panel/xray/disaster/toggle', { kind, enabled: String(enabled) }); if (msg?.success) { await load(); emit('refresh'); } }
onMounted(load);
</script>

<template>
  <a-space direction="vertical" :size="16" style="width: 100%">
    <a-card title="容灾节点" size="small"><template #extra><a-button type="primary" size="small" @click="openNode">{{ cfg.node ? '重新选择' : '选择出站' }}</a-button></template><a-descriptions v-if="cfg.node" size="small" :column="3"><a-descriptions-item label="Tag">{{ cfg.node.tag }}</a-descriptions-item><a-descriptions-item label="地址">{{ cfg.node.settings?.servers?.[0]?.address }}:{{ cfg.node.settings?.servers?.[0]?.port }}</a-descriptions-item><a-descriptions-item label="协议">Shadowsocks</a-descriptions-item></a-descriptions><span v-else>尚未选择容灾出站</span></a-card>
    <a-card title="手动容灾切换" size="small"><template #extra><a-switch :checked="cfg.manual.enabled" :disabled="cfg.auto.enabled" checked-children="开启" un-checked-children="关闭" @change="(v) => toggle('manual', v)" /></template><a-form layout="vertical"><a-form-item label="路由规则（已排除序号 1、2、3）"><a-select v-model:value="cfg.manual.ruleIndexes" mode="multiple" :options="rules" placeholder="选择要切换的路由规则" /></a-form-item><a-button :disabled="cfg.manual.enabled" @click="saveMode('manual')">保存手动配置</a-button></a-form></a-card>
    <a-card title="自动容灾切换" size="small"><template #extra><a-space><a-button size="small" @click="recordsOpen = true">自动容灾记录</a-button><a-switch :checked="cfg.auto.enabled" :disabled="cfg.manual.enabled" checked-children="开启" un-checked-children="关闭" @change="(v) => toggle('auto', v)" /></a-space></template><a-alert v-if="cfg.auto.lastError" type="error" show-icon :message="cfg.auto.lastError" style="margin-bottom: 12px" /><a-form layout="vertical"><a-form-item label="监测出站（已排除 direct、blocked）"><a-select v-model:value="cfg.auto.outboundTags" mode="multiple" :options="outbounds" placeholder="选择 HTTP 检测出站" /></a-form-item><a-form-item label="可切换的路由规则"><a-select v-model:value="cfg.auto.ruleIndexes" mode="multiple" :options="rules" placeholder="选择路由规则" /></a-form-item><a-form-item label="HTTP 检测间隔（秒）"><a-input-number v-model:value="cfg.auto.interval" :min="1" :max="86400" /></a-form-item><a-button :disabled="cfg.auto.enabled" @click="saveMode('auto')">保存自动配置</a-button><span class="hint">每个监测出站独立切换：连续 3 次失败只切入对应路由，连续 3 次正常只切回对应路由；每次切入、切回都会记录。</span></a-form></a-card>
  </a-space>
  <a-modal v-model:open="nodeOpen" title="选择容灾 Shadowsocks 出站" @ok="saveNode"><a-form layout="vertical"><a-form-item label="出站" required><a-select v-model:value="node.tag" :options="fallbackOptions" placeholder="选择 Shadowsocks 出站" /></a-form-item></a-form></a-modal>
  <a-modal v-model:open="recordsOpen" title="自动容灾记录" :footer="null" width="850px"><a-table :data-source="cfg.records" :pagination="false" row-key="time" size="small"><a-table-column title="时间" data-index="time"><template #default="{ text }">{{ new Date(text * 1000).toLocaleString() }}</template></a-table-column><a-table-column title="路由规则" data-index="rule" /><a-table-column title="原出站" data-index="original" /><a-table-column title="容灾节点" data-index="fallback" /><a-table-column title="事件" data-index="event" /><a-table-column title="检测结果" data-index="result" /></a-table></a-modal>
</template>
<style scoped>.hint { margin-left: 12px; color: #888; }</style>
