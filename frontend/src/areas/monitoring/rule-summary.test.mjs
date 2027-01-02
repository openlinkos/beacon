import assert from 'node:assert/strict'
import test from 'node:test'
import { plainSummary } from './rule-summary.ts'

test('a summary loses the variables at its ends, with what tied them on', () => {
  assert.equal(plainSummary('CPU usage is high on {{ $labels.host }}'), 'CPU usage is high')
  assert.equal(plainSummary('Inodes are running out on {{ $labels.host }}: {{ $labels.mountpoint }}'), 'Inodes are running out')
  assert.equal(plainSummary('Disk space low ({{ $labels.mountpoint }})'), 'Disk space low')
  assert.equal(plainSummary('VictoriaMetrics is running out of disk'), 'VictoriaMetrics is running out of disk')
})

test('a Chinese summary loses them too', () => {
  assert.equal(plainSummary('{{ $labels.host }} conntrack \u8868\u5c06\u6ee1'), 'conntrack \u8868\u5c06\u6ee1')
  assert.equal(plainSummary('{{ $labels.host }} CPU \u4f7f\u7528\u7387\u8fc7\u9ad8'), 'CPU \u4f7f\u7528\u7387\u8fc7\u9ad8')
  assert.equal(plainSummary('{{ $labels.host }} \u7684\u5185\u5b58\u4e0d\u8db3'), '\u5185\u5b58\u4e0d\u8db3')
  assert.equal(plainSummary('\u4e3b\u673a {{ $labels.host }} \u4e0a\u7684\u78c1\u76d8\u7a7a\u95f4\u4e0d\u8db3\uff1a{{ $labels.mountpoint }}'), '\u78c1\u76d8\u7a7a\u95f4\u4e0d\u8db3')
  assert.equal(plainSummary('\u78c1\u76d8\u7a7a\u95f4\u4e0d\u8db3\uff08{{ $labels.host }}\uff09'), '\u78c1\u76d8\u7a7a\u95f4\u4e0d\u8db3')
})

test('no line is left when a variable is in the middle, or was the subject', () => {
  assert.equal(plainSummary('The gateway fails {{ $labels.route }} requests'), '')
  assert.equal(plainSummary('{{ $labels.location }} is not in the DNS rotation {{ $labels.rotation }}'), '')
  assert.equal(plainSummary('Load is {{ $value }} on {{ $labels.host }}'), '')
  assert.equal(plainSummary('{{ $labels.host }}'), '')
  assert.equal(plainSummary(undefined), '')
})
