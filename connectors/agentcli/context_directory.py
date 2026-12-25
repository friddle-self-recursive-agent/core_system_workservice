"""Install a cored context snapshot outside the checkout for one execution."""
from contextlib import contextmanager
import hashlib
import json
from pathlib import Path
import tempfile
import unicodedata


def checked_path(ref):
    parts = ref.split('/')
    if (len(parts) < 3 or parts[0] not in ('DesignDoc', 'Doc', 'Rule')
            or any(k in ('', '.', '..') for k in parts) or '\\' in ref
            or any(unicodedata.category(c) == 'Cc' for c in ref)):
        raise ValueError('invalid context path')
    return Path(*parts)


@contextmanager
def install(bundle, parent=None):
    """A supervisor should bind the resulting tree read-only into its sandbox."""
    if bundle.get('version') != 1 or not bundle.get('files'):
        raise ValueError('invalid context directory')
    with tempfile.TemporaryDirectory(prefix='context-', dir=parent) as temp:
        root = Path(temp)
        index = []
        checksum = hashlib.sha256()
        for item in bundle['files']:
            ref = item['ref']
            path = root / checked_path(ref)
            data = item['content'].encode('utf-8')
            sha = hashlib.sha256(data).hexdigest()
            if not data or sha != item['sha256']:
                raise ValueError('invalid context content')
            checksum.update((ref+'\0'+sha+'\n').encode('utf-8'))
            path.parent.mkdir(parents=True, exist_ok=True)
            with path.open('xb') as out:
                out.write(data)
            path.chmod(0o400)
            index.append({k:item[k] for k in ('ref', 'revision', 'selector', 'sha256') if k in item})
        if checksum.hexdigest() != bundle['sha256']:
            raise ValueError('incomplete context directory')
        manifest = root/'INDEX.json'
        manifest.write_text(json.dumps(index, ensure_ascii=False, indent=2)+'\n', encoding='utf-8')
        manifest.chmod(0o400)
        dirs = [root] + [p for p in root.rglob('*') if p.is_dir()]
        try:
            for directory in dirs:
                directory.chmod(0o500)
            yield root
        finally:
            for directory in dirs:
                if not directory.is_symlink() and directory.is_dir():
                    directory.chmod(0o700)
