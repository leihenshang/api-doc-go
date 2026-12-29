package job

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
)

const (
	// backupMagic 标识本服务生成的加密备份文件；恢复时据此判断是否为密文。
	backupMagic = "APDOCBK1"
	// backupFormatVersion 当前加密容器版本。
	backupFormatVersion = byte(1)
	// backupNoncePrefixLen 随机前缀长度；每块 nonce = 前缀(8) || 块序号(4)。
	backupNoncePrefixLen = 8
	// backupChunkSize 流式加密的明文块大小（64 KiB），避免整库读入内存。
	backupChunkSize = 64 * 1024
	// backupKeyContext 密钥派生的域分隔前缀（避免与其它用途的 SHA-256 派生冲突）。
	backupKeyContext = "apidoc-backup-key-v1:"
	// backupEncSuffix 加密备份的统一后缀。
	backupEncSuffix = ".enc"
)

var (
	// ErrBackupWrongKey 表示解密失败：密钥错误或备份被篡改/损坏。
	ErrBackupWrongKey = errors.New("backup: 解密失败（密钥错误或文件损坏/被篡改）")
	// ErrBackupNotEncrypted 表示文件不是本服务的加密备份格式。
	ErrBackupNotEncrypted = errors.New("backup: 不是加密备份文件")
	// ErrBackupTruncated 表示加密备份在结束标记前就结束了。
	ErrBackupTruncated = errors.New("backup: 加密备份被截断")
)

// deriveBackupKey 把口令派生为 32 字节 AES-256 密钥（SHA-256(context||口令)）。
// 口令应使用高熵随机串（如 `openssl rand -hex 32`）；该派生是确定性的，便于恢复。
func deriveBackupKey(passphrase string) [32]byte {
	return sha256.Sum256([]byte(backupKeyContext + passphrase))
}

// newBackupGCM 构造 AES-256-GCM 实例。
func newBackupGCM(passphrase string) (cipher.AEAD, error) {
	key := deriveBackupKey(passphrase)
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, fmt.Errorf("backup: 初始化 AES: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("backup: 初始化 GCM: %w", err)
	}
	return gcm, nil
}

// chunkNonce 构造第 index 块的 12 字节 nonce（8 字节随机前缀 + 4 字节大端序号）。
func chunkNonce(prefix []byte, index uint32) []byte {
	nonce := make([]byte, backupNoncePrefixLen+4)
	copy(nonce, prefix)
	binary.BigEndian.PutUint32(nonce[backupNoncePrefixLen:], index)
	return nonce
}

// writeAll 写完整个 buf，短写按错误处理。
func writeAll(w io.Writer, buf []byte) error {
	for len(buf) > 0 {
		n, err := w.Write(buf)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		buf = buf[n:]
	}
	return nil
}

// writeSealedChunk 写入一条记录：4 字节大端长度 + GCM 密文（含 tag）。
func writeSealedChunk(out io.Writer, gcm cipher.AEAD, header, prefix []byte, idx uint32, plain []byte) error {
	sealed := gcm.Seal(nil, chunkNonce(prefix, idx), plain, header)
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(sealed)))
	if err := writeAll(out, lenBuf[:]); err != nil {
		return fmt.Errorf("backup: 写加密备份: %w", err)
	}
	if err := writeAll(out, sealed); err != nil {
		return fmt.Errorf("backup: 写加密备份: %w", err)
	}
	return nil
}

// encryptStream 分块加密 in 写入 out，最后写一条空明文终止记录以发现截断。
func encryptStream(in io.Reader, out io.Writer, gcm cipher.AEAD, header, prefix []byte) error {
	buf := make([]byte, backupChunkSize)
	var idx uint32
	for {
		n, rerr := in.Read(buf)
		if n > 0 {
			if err := writeSealedChunk(out, gcm, header, prefix, idx, buf[:n]); err != nil {
				return err
			}
			idx++
			if idx == 0 {
				return fmt.Errorf("backup: 备份过大，分块计数溢出")
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return fmt.Errorf("backup: 读取明文备份: %w", rerr)
		}
	}
	return writeSealedChunk(out, gcm, header, prefix, idx, nil)
}

// encryptBackupFile 用口令派生的 AES-256-GCM 密钥把 src 流式加密写入 dst（0600）。
//
// 文件格式：magic(8) + version(1) + noncePrefix(8) + 若干记录（4 字节大端长度 + 密文）；
// header 作为 AAD 绑定所有块，每块 nonce 由前缀加块序号构成（随机前缀保证同密钥下
// 不同备份的 nonce 不重复）。
func encryptBackupFile(src, dst, passphrase string) error {
	if passphrase == "" {
		return fmt.Errorf("backup: 加密口令为空")
	}
	gcm, err := newBackupGCM(passphrase)
	if err != nil {
		return err
	}
	prefix := make([]byte, backupNoncePrefixLen)
	if _, err := rand.Read(prefix); err != nil {
		return fmt.Errorf("backup: 生成 nonce: %w", err)
	}
	header := make([]byte, 0, len(backupMagic)+1+backupNoncePrefixLen)
	header = append(header, backupMagic...)
	header = append(header, backupFormatVersion)
	header = append(header, prefix...)

	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("backup: 打开明文备份: %w", err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("backup: 创建加密备份: %w", err)
	}
	if err := writeEncryptedFile(in, out, gcm, header, prefix); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return fmt.Errorf("backup: 落盘加密备份: %w", err)
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return fmt.Errorf("backup: 关闭加密备份: %w", err)
	}
	return nil
}

// writeEncryptedFile 写 header 与密文流。
func writeEncryptedFile(in io.Reader, out io.Writer, gcm cipher.AEAD, header, prefix []byte) error {
	if err := writeAll(out, header); err != nil {
		return fmt.Errorf("backup: 写加密备份: %w", err)
	}
	return encryptStream(in, out, gcm, header, prefix)
}

// readBackupHeader 读取并校验加密备份头，返回 header 与 nonce 前缀。
func readBackupHeader(in io.Reader) (header, prefix []byte, err error) {
	header = make([]byte, len(backupMagic)+1+backupNoncePrefixLen)
	if _, err := io.ReadFull(in, header); err != nil {
		return nil, nil, ErrBackupNotEncrypted
	}
	if !bytes.HasPrefix(header, []byte(backupMagic)) {
		return nil, nil, ErrBackupNotEncrypted
	}
	if header[len(backupMagic)] != backupFormatVersion {
		return nil, nil, fmt.Errorf("backup: 不支持的加密备份版本 %d", header[len(backupMagic)])
	}
	prefix = header[len(backupMagic)+1:]
	return header, prefix, nil
}

// decryptStream 逐块解密 in 写入 out，必须看到终止记录且其后无多余数据。
func decryptStream(in io.Reader, out io.Writer, gcm cipher.AEAD, header, prefix []byte) error {
	maxSealed := backupChunkSize + gcm.Overhead()
	minSealed := gcm.Overhead()
	var idx uint32
	for {
		var lenBuf [4]byte
		if _, err := io.ReadFull(in, lenBuf[:]); err != nil {
			return ErrBackupTruncated
		}
		size := int(binary.BigEndian.Uint32(lenBuf[:]))
		if size < minSealed || size > maxSealed {
			return fmt.Errorf("backup: 加密备份格式非法")
		}
		sealed := make([]byte, size)
		if _, err := io.ReadFull(in, sealed); err != nil {
			return ErrBackupTruncated
		}
		plain, err := gcm.Open(nil, chunkNonce(prefix, idx), sealed, header)
		if err != nil {
			return ErrBackupWrongKey
		}
		if len(plain) == 0 {
			var extra [1]byte
			if n, _ := in.Read(extra[:]); n > 0 {
				return fmt.Errorf("backup: 加密备份尾部有多余数据")
			}
			return nil
		}
		if err := writeAll(out, plain); err != nil {
			return fmt.Errorf("backup: 写解密内容: %w", err)
		}
		idx++
		if idx == 0 {
			return fmt.Errorf("backup: 加密备份分块计数溢出")
		}
	}
}

// decryptBackupFile 解密加密备份到 dst（0600）；密钥错误/篡改/截断都会失败并清理 dst。
func decryptBackupFile(src, dst, passphrase string) error {
	if passphrase == "" {
		return ErrBackupWrongKey
	}
	gcm, err := newBackupGCM(passphrase)
	if err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("backup: 打开加密备份: %w", err)
	}
	defer in.Close()
	header, prefix, err := readBackupHeader(in)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("backup: 创建解密临时文件: %w", err)
	}
	if err := decryptStream(in, out, gcm, header, prefix); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return fmt.Errorf("backup: 落盘解密文件: %w", err)
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return fmt.Errorf("backup: 关闭解密文件: %w", err)
	}
	return nil
}

// isEncryptedBackup 读取文件头判断是否为加密备份（只看 magic，不做解密）。
func isEncryptedBackup(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	buf := make([]byte, len(backupMagic))
	n, err := io.ReadFull(f, buf)
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return n == len(backupMagic) && string(buf) == backupMagic, nil
}

// decryptBackupToTemp 把加密备份解密到 dir 下的唯一临时文件（0600），返回其路径。
// 调用方负责在恢复完成后删除该文件。
func decryptBackupToTemp(src, key, dir string) (string, error) {
	f, err := os.CreateTemp(dir, ".apidoc-restore-*.dec")
	if err != nil {
		return "", fmt.Errorf("restore: 创建解密临时文件: %w", err)
	}
	tmp := f.Name()
	_ = f.Close()
	if err := decryptBackupFile(src, tmp, key); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return tmp, nil
}

// EncryptBytes 用与备份加密相同的 AES-256-GCM 流式格式加密内存中的数据
// （magic + version + nonce 前缀 + 分块密文）。供系统数据导出等内存导出包复用，
// 与文件备份使用同一套密钥派生与容器格式，因此 BACKUP_ENCRYPT_KEY 通用。
func EncryptBytes(plain []byte, passphrase string) ([]byte, error) {
	if passphrase == "" {
		return nil, fmt.Errorf("backup: 加密口令为空")
	}
	gcm, err := newBackupGCM(passphrase)
	if err != nil {
		return nil, err
	}
	prefix := make([]byte, backupNoncePrefixLen)
	if _, err := rand.Read(prefix); err != nil {
		return nil, fmt.Errorf("backup: 生成 nonce: %w", err)
	}
	header := make([]byte, 0, len(backupMagic)+1+backupNoncePrefixLen)
	header = append(header, backupMagic...)
	header = append(header, backupFormatVersion)
	header = append(header, prefix...)
	var out bytes.Buffer
	out.Write(header)
	if err := encryptStream(bytes.NewReader(plain), &out, gcm, header, prefix); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// DecryptBytes 解密 EncryptBytes 生成的数据；密钥错误/截断/篡改返回错误。
func DecryptBytes(cipherText []byte, passphrase string) ([]byte, error) {
	if passphrase == "" {
		return nil, ErrBackupWrongKey
	}
	gcm, err := newBackupGCM(passphrase)
	if err != nil {
		return nil, err
	}
	header, prefix, err := readBackupHeader(bytes.NewReader(cipherText))
	if err != nil {
		return nil, err
	}
	rest := cipherText[len(header):]
	var out bytes.Buffer
	if err := decryptStream(bytes.NewReader(rest), &out, gcm, header, prefix); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// IsEncryptedBytes 判断字节流是否为本服务的加密容器（只看 magic）。
func IsEncryptedBytes(data []byte) bool {
	return len(data) >= len(backupMagic) && string(data[:len(backupMagic)]) == backupMagic
}
