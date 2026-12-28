import assert from 'node:assert/strict'
import test from 'node:test'
import { mailSecurityFor } from '../app/utils/mail.ts'

test('a port with a security of its own suggests it', () => {
  assert.equal(mailSecurityFor('465', 'starttls'), 'tls')
  assert.equal(mailSecurityFor('465', ''), 'tls')
  assert.equal(mailSecurityFor(' 465 ', 'none'), 'tls')
  assert.equal(mailSecurityFor('587', 'tls'), 'starttls')
})

test('nothing to say when they agree, or for any other port', () => {
  assert.equal(mailSecurityFor('465', 'tls'), '')
  assert.equal(mailSecurityFor('587', ''), '')
  assert.equal(mailSecurityFor('', 'tls'), '')
  assert.equal(mailSecurityFor('2525', 'none'), '')
})
