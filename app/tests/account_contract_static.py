"""No network: validate native/backend OCC contract and no automatic conflict POST."""
from pathlib import Path
import re
root = Path(__file__).resolve().parents[2]
s = (root / 'app/WBAccounts.m').read_text()
g = (root / 'go/accounts.go').read_text()
assert '[req setValue:revision forHTTPHeaderField:@"If-Match"]' in s
assert 'if (revision.length)' in s
assert '[http valueForHTTPHeaderField:@"ETag"]' in s
assert 'if (!revision.length && [json[@"revision"] isKindOfClass:NSString.class]) revision = json[@"revision"];' in s
assert 'revision:revision completion:' in s
assert s.count('[self saveDict:dict revision:revision completion:completion]') == 2
block = s.split('if (http.statusCode == 409) {',1)[1].split('BOOL ok =',1)[0]
assert '[self readSnapshot:' in block and 'completion(NO,' in block
assert 'request:@"POST"' not in block and '[self saveDict:' not in block
assert 'return;' in block
assert 'if (!dict) { done(nil,nil,@"账号原数据无效，拒绝覆盖"); return; }' in s
assert 'if (![list isKindOfClass:NSArray.class]) return nil;' in s
assert 'r.Header.Get("If-Match")' in g
assert 'w.Header().Set("ETag", accountRevision(b))' in g
assert '"revision": accountRevision(b)' in g
assert 'fmt.Sprintf("\\"%x\\"", s[:])' in g
assert 'expected != "" && expected != accountRevision(old)' in g
assert 'code = 409' in g
print('PASS native/backend ETag verbatim, revision fallback, optional If-Match, 409 GET-only refresh, invalid raw fail-closed (static)')
