from pathlib import Path
r = Path(__file__).resolve().parents[2]
server = (r/'app/WBServer.m').read_text()
coordinator = (r/'app/WBRunCoordinator.m').read_text()
view = (r/'app/WBStatusViewController.m').read_text()
policy = (r/'app/WBRunNoticePolicy.h').read_text()
bridge = (r/'go/ioslib.go').read_text()
header = (r/'out/libwbgateway.h').read_text()
assert 'WBG_RuntimeGeneration' in header and '//export WBG_RuntimeGeneration' in bridge
assert 'WBG_State() != WBServerStateStopped' in server
assert 'WBG_RuntimeGeneration() != generation' in server
assert '[self goLastError]' in server and 'WBG_Free((char *)c)' in server
capture = coordinator.index('captureRetirementErrorForGeneration:runtime')
assert capture < coordinator.index('WBRunAction action = WBRunNext(') < coordinator.index('[srv startAsync:')
assert coordinator.index('WBRunNoticeRetirement(', capture) < coordinator.index('WBRunAction action = WBRunNext(')
assert 'self.statusMessage = self.statusMessage.length ?' in coordinator[capture:coordinator.index('WBRunAction action = WBRunNext(')]
assert '[self notify]' in coordinator[capture:coordinator.index('WBRunAction action = WBRunNext(')]
assert 'WBRunNoticeReset(&_notice)' in coordinator
assert 'token != p->operation || token != p->generation' in policy
assert 'WBRunNoticeObserveStart(&self->_notice, &self->_policy, token, runtimeGeneration)' in coordinator
assert 'if (action == WBRunStop) _notice.managedStop = true;' in coordinator
assert 'NSString *message = run.statusMessage' in view and '_runtimeMessageView.text = message' in view
assert 's->seen & (1U << WBRunNoticeRetiredWithError)' in policy
print('PASS static production wiring: pre-Start owned capture, runtime identity, old-operation gate, intent reset, managed Stop, retained visible UITextView, ABI declarations')
