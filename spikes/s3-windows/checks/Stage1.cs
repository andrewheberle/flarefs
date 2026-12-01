// Stage-1 Share mode checks for spike S3 (#13, #14), compiled by
// run-share-checks.ps1 with Add-Type. Each case runs twice: once with both
// handles on a local NTFS folder (the reference), and once with the first
// handle on one mount of the Volume and the second on the other (two
// Sessions). Results are NTSTATUS names, so the two runs compare directly.
//
// Everything goes through ntdll so dispositions (supersede, overwrite) and
// the classic delete and rename calls are exactly what's asked for.
using System;
using System.Collections.Generic;
using System.Runtime.InteropServices;
using System.Text;

namespace FlareFSStage1 {
    public class Row {
        public string Case;   // open, rename-over, rename-folder, delete-pending
        public string First;  // first handle: access/share, e.g. "RW-/R--"
        public string Second; // second operation, e.g. "R--/RWD overwrite"
        public string Ntfs;   // outcome on local NTFS
        public string Volume; // outcome across two Sessions
        public string Verdict; // match, deviation, MISMATCH
    }

    public static class Engine {
        const uint FILE_READ_DATA = 0x1, FILE_WRITE_DATA = 0x2, FILE_READ_ATTRIBUTES = 0x80;
        const uint DELETE = 0x10000, SYNCHRONIZE = 0x100000;
        const uint FILE_DIRECTORY_FILE = 0x1, FILE_SYNCHRONOUS_IO_NONALERT = 0x20, FILE_NON_DIRECTORY_FILE = 0x40;
        const uint FILE_SUPERSEDE = 0, FILE_OPEN = 1, FILE_OVERWRITE = 4;
        const int FileRenameInformation = 10, FileDispositionInformation = 13;

        [StructLayout(LayoutKind.Sequential)]
        struct IoStatusBlock { public IntPtr Status; public IntPtr Information; }

        [StructLayout(LayoutKind.Sequential)]
        struct UnicodeString { public ushort Length; public ushort MaximumLength; public IntPtr Buffer; }

        [StructLayout(LayoutKind.Sequential)]
        struct ObjectAttributes {
            public int Length; public IntPtr RootDirectory; public IntPtr ObjectName;
            public uint Attributes; public IntPtr SecurityDescriptor; public IntPtr SecurityQualityOfService;
        }

        [DllImport("ntdll.dll")]
        static extern int NtCreateFile(out IntPtr handle, uint access, ref ObjectAttributes oa, out IoStatusBlock iosb,
            IntPtr allocationSize, uint attributes, uint share, uint disposition, uint options, IntPtr ea, uint eaLength);

        [DllImport("ntdll.dll")]
        static extern int NtSetInformationFile(IntPtr handle, out IoStatusBlock iosb, IntPtr info, uint length, int infoClass);

        [DllImport("ntdll.dll")]
        static extern int NtClose(IntPtr handle);

        [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
        static extern bool DeleteFileW(string path);

        static readonly Dictionary<uint, string> Names = new Dictionary<uint, string> {
            { 0x00000000, "OK" },
            { 0xC0000043, "SHARING_VIOLATION" },
            { 0xC0000022, "ACCESS_DENIED" },
            { 0xC0000056, "DELETE_PENDING" },
            { 0xC0000034, "NOT_FOUND" },
            { 0xC000003A, "PATH_NOT_FOUND" },
            { 0xC0000035, "NAME_COLLISION" },
            { 0xC00000BA, "IS_A_DIRECTORY" },
            { 0xC0000101, "DIR_NOT_EMPTY" },
            { 0xC000000D, "INVALID_PARAMETER" },
            { 0xC0000121, "CANNOT_DELETE" },
        };

        static string Name(int status) {
            string n;
            return Names.TryGetValue((uint)status, out n) ? n : ("0x" + ((uint)status).ToString("X8"));
        }

        // Open calls NtCreateFile on a Win32 path, returning the NTSTATUS and
        // the handle (IntPtr.Zero on failure).
        static int Open(string path, uint access, uint share, uint disposition, bool dir, out IntPtr handle) {
            string nt = @"\??\" + path;
            IntPtr buf = Marshal.StringToHGlobalUni(nt);
            IntPtr us = Marshal.AllocHGlobal(Marshal.SizeOf(typeof(UnicodeString)));
            try {
                var u = new UnicodeString { Length = (ushort)(nt.Length * 2), MaximumLength = (ushort)(nt.Length * 2 + 2), Buffer = buf };
                Marshal.StructureToPtr(u, us, false);
                var oa = new ObjectAttributes { Length = Marshal.SizeOf(typeof(ObjectAttributes)), ObjectName = us, Attributes = 0x40 /* OBJ_CASE_INSENSITIVE */ };
                IoStatusBlock iosb;
                uint options = FILE_SYNCHRONOUS_IO_NONALERT | (dir ? FILE_DIRECTORY_FILE : FILE_NON_DIRECTORY_FILE);
                int status = NtCreateFile(out handle, access | FILE_READ_ATTRIBUTES | SYNCHRONIZE, ref oa, out iosb,
                    IntPtr.Zero, 0, share, disposition, options, IntPtr.Zero, 0);
                if (status != 0) handle = IntPtr.Zero;
                return status;
            } finally {
                Marshal.FreeHGlobal(us);
                Marshal.FreeHGlobal(buf);
            }
        }

        static void Close(IntPtr h) { if (h != IntPtr.Zero) NtClose(h); }

        // Probe opens a path for attributes only, sharing everything: what
        // any other application would see.
        static string Probe(string path) {
            IntPtr h;
            int st = Open(path, 0, 7, FILE_OPEN, false, out h);
            Close(h);
            return Name(st);
        }

        // MarkDelete sets the classic delete disposition (not POSIX).
        static int MarkDelete(IntPtr h) {
            IntPtr info = Marshal.AllocHGlobal(4);
            try {
                Marshal.WriteInt32(info, 1); // FILE_DISPOSITION_INFORMATION.DeleteFile = TRUE
                IoStatusBlock iosb;
                return NtSetInformationFile(h, out iosb, info, 1, FileDispositionInformation);
            } finally { Marshal.FreeHGlobal(info); }
        }

        // Rename does a classic rename (FileRenameInformation, not the POSIX
        // Ex form) of an open handle to a full Win32 path.
        static int Rename(IntPtr h, string target, bool replace) {
            string nt = @"\??\" + target;
            byte[] name = Encoding.Unicode.GetBytes(nt);
            // x64 FILE_RENAME_INFORMATION: BOOLEAN at 0, HANDLE at 8, ULONG
            // length at 16, WCHAR name at 20.
            int size = 20 + name.Length + 2;
            IntPtr info = Marshal.AllocHGlobal(size);
            try {
                for (int i = 0; i < size; i++) Marshal.WriteByte(info, i, 0);
                Marshal.WriteByte(info, 0, (byte)(replace ? 1 : 0));
                Marshal.WriteInt32(info, 16, name.Length);
                Marshal.Copy(name, 0, IntPtr.Add(info, 20), name.Length);
                IoStatusBlock iosb;
                return NtSetInformationFile(h, out iosb, info, (uint)size, FileRenameInformation);
            } finally { Marshal.FreeHGlobal(info); }
        }

        static void Ensure(string path) {
            if (!System.IO.File.Exists(path)) System.IO.File.WriteAllBytes(path, new byte[] { 1, 2, 3 });
        }

        // --- the Share mode rule's view of access ----------------------------

        // Bits 0-2 of a combination index: read, write, delete.
        static uint Access(int i) {
            return ((i & 1) != 0 ? FILE_READ_DATA : 0) | ((i & 2) != 0 ? FILE_WRITE_DATA : 0) | ((i & 4) != 0 ? DELETE : 0);
        }

        static string Rwd(int i) {
            return ((i & 1) != 0 ? "R" : "-") + ((i & 2) != 0 ? "W" : "-") + ((i & 4) != 0 ? "D" : "-");
        }

        static string DispName(uint d) { return d == FILE_OPEN ? "open" : d == FILE_OVERWRITE ? "overwrite" : "supersede"; }

        // Checked is the access an open is checked with, as R/W/D bits: the
        // disposition adds write (overwrite) or delete (supersede).
        static int Checked(int access, uint disposition) {
            if (disposition == FILE_OVERWRITE) return access | 2;
            if (disposition == FILE_SUPERSEDE) return access | 4;
            return access;
        }

        // SkipsServer mirrors api.SkipsServer: opens with no read, write or
        // delete, and opens that only read and share everything, never reach
        // the server, so other Sessions' opens can't see them.
        public static bool SkipsServer(int checkedAccess, int share) {
            return checkedAccess == 0 || (checkedAccess == 1 && share == 7);
        }

        static string Verdict(string ntfs, string volume, bool skipped) {
            if (ntfs == volume) return "match";
            // The documented gap: an open that skipped the server didn't
            // block, or wasn't blocked by, the other Session.
            if (skipped) return "deviation";
            return "MISMATCH";
        }

        // --- cases -------------------------------------------------------------

        static readonly uint[] Dispositions = { FILE_OPEN, FILE_OVERWRITE, FILE_SUPERSEDE };

        // OpenPair opens a first handle on pathA and a second on pathB, and
        // returns the second open's outcome.
        static string OpenPair(string pathA, string pathB, int a1, int s1, int a2, int s2, uint d2) {
            IntPtr h1, h2;
            int st1 = Open(pathA, Access(a1), (uint)s1, FILE_OPEN, false, out h1);
            if (st1 != 0) return "first:" + Name(st1);
            int st2 = Open(pathB, Access(a2), (uint)s2, d2, false, out h2);
            Close(h2);
            Close(h1);
            return Name(st2);
        }

        // OpenMatrix runs every first open (access x Share mode, disposition
        // open) against every second open (access x Share mode x open,
        // overwrite, supersede). step > 1 runs every step-th pair, for a
        // quicker sample.
        public static List<Row> OpenMatrix(string ntfsFile, string volFileA, string volFileB, int step) {
            Ensure(ntfsFile);
            Ensure(volFileA);
            var rows = new List<Row>();
            int n = 0;
            for (int a1 = 0; a1 < 8; a1++)
            for (int s1 = 0; s1 < 8; s1++)
            for (int a2 = 0; a2 < 8; a2++)
            for (int s2 = 0; s2 < 8; s2++)
            foreach (uint d2 in Dispositions) {
                if (n++ % step != 0) continue;
                string ntfs = OpenPair(ntfsFile, ntfsFile, a1, s1, a2, s2, d2);
                string vol = OpenPair(volFileA, volFileB, a1, s1, a2, s2, d2);
                bool skipped = SkipsServer(a1, s1) || SkipsServer(Checked(a2, d2), s2);
                rows.Add(new Row {
                    Case = "open", First = Rwd(a1) + "/" + Rwd(s1), Second = Rwd(a2) + "/" + Rwd(s2) + " " + DispName(d2),
                    Ntfs = ntfs, Volume = vol, Verdict = Verdict(ntfs, vol, skipped),
                });
            }
            return rows;
        }

        // RenameOver: with a first handle open on the target (from side A),
        // rename another file onto it, replacing it (from side B).
        static string RenameOver(string dirA, string dirB, int a1, int s1) {
            string target = "target.bin", source = "source.bin";
            Ensure(System.IO.Path.Combine(dirA, target));
            Ensure(System.IO.Path.Combine(dirB, source));
            IntPtr h1, hs;
            int st = Open(System.IO.Path.Combine(dirA, target), Access(a1), (uint)s1, FILE_OPEN, false, out h1);
            if (st != 0) return "first:" + Name(st);
            try {
                st = Open(System.IO.Path.Combine(dirB, source), DELETE, 7, FILE_OPEN, false, out hs);
                if (st != 0) return "source:" + Name(st);
                try { return Name(Rename(hs, System.IO.Path.Combine(dirB, target), true)); } finally { Close(hs); }
            } finally { Close(h1); }
        }

        // RenameFolder: with a first handle open on a file inside a folder
        // (from side A), rename the folder (from side B), then put it back.
        static string RenameFolder(string dirA, string dirB, int a1, int s1) {
            string folder = System.IO.Path.Combine(dirB, "folder"), moved = System.IO.Path.Combine(dirB, "folder-moved");
            IntPtr h1, hd;
            int st = Open(System.IO.Path.Combine(dirA, @"folder\inner.bin"), Access(a1), (uint)s1, FILE_OPEN, false, out h1);
            if (st != 0) return "first:" + Name(st);
            try {
                st = Open(folder, DELETE, 7, FILE_OPEN, true, out hd);
                if (st != 0) return "folder:" + Name(st);
                try {
                    int r = Rename(hd, moved, false);
                    if (r == 0) Rename(hd, folder, false);
                    return Name(r);
                } finally { Close(hd); }
            } finally { Close(h1); }
        }

        // DeletePending: with a first handle open (side A), open the file for
        // delete and mark it (side B), then probe it from both sides while
        // it's pending, after the marking handle closes, and at the end.
        static string DeletePending(string dirA, string dirB, int a1, int s1) {
            string name = "pending.bin";
            string pathA = System.IO.Path.Combine(dirA, name), pathB = System.IO.Path.Combine(dirB, name);
            Ensure(pathA);
            IntPtr h1, h2;
            int st = Open(pathA, Access(a1), (uint)s1, FILE_OPEN, false, out h1);
            if (st != 0) return "first:" + Name(st);
            var sb = new StringBuilder();
            try {
                st = Open(pathB, DELETE, 7, FILE_OPEN, false, out h2);
                sb.Append("open=").Append(Name(st));
                if (st != 0) return sb.ToString();
                int m = MarkDelete(h2);
                sb.Append(" mark=").Append(Name(m));
                sb.Append(" probeA=").Append(Probe(pathA)).Append(" probeB=").Append(Probe(pathB));
                Close(h2);
                h2 = IntPtr.Zero;
                sb.Append(" afterMarker=").Append(Probe(pathA));
            } finally { Close(h1); }
            sb.Append(" end=").Append(Probe(pathA));
            return sb.ToString();
        }

        delegate string Scenario(string dirA, string dirB, int a1, int s1);

        // NamespaceCases runs the rename and delete cases for every first
        // handle (access x Share mode). Each side has its own folder: on NTFS
        // both "sides" are the same folder.
        public static List<Row> NamespaceCases(string ntfsDir, string volDirA, string volDirB) {
            var rows = new List<Row>();
            foreach (string d in new[] { ntfsDir, volDirA }) {
                System.IO.Directory.CreateDirectory(System.IO.Path.Combine(d, "folder"));
                Ensure(System.IO.Path.Combine(d, @"folder\inner.bin"));
            }
            var cases = new List<KeyValuePair<string, Scenario>> {
                new KeyValuePair<string, Scenario>("rename-over", RenameOver),
                new KeyValuePair<string, Scenario>("rename-folder", RenameFolder),
                new KeyValuePair<string, Scenario>("delete-pending", DeletePending),
            };
            foreach (var c in cases)
            for (int a1 = 0; a1 < 8; a1++)
            for (int s1 = 0; s1 < 8; s1++) {
                string ntfs = c.Value(ntfsDir, ntfsDir, a1, s1);
                string vol = c.Value(volDirA, volDirB, a1, s1);
                rows.Add(new Row {
                    Case = c.Key, First = Rwd(a1) + "/" + Rwd(s1), Second = c.Key,
                    Ntfs = ntfs, Volume = vol, Verdict = Verdict(ntfs, vol, SkipsServer(a1, s1)),
                });
            }
            return rows;
        }

        // PlainDelete shows what DeleteFileW does while another handle that
        // shares delete is open. Windows 11 tries a POSIX delete first, which
        // local NTFS accepts (the name goes at once) and the spike refuses,
        // falling back to a classic delete (the name stays until the other
        // handle closes). Reported, never a mismatch.
        public static Row PlainDelete(string ntfsDir, string volDirA, string volDirB) {
            Func<string, string, string> run = (dirA, dirB) => {
                string pathA = System.IO.Path.Combine(dirA, "plain.bin"), pathB = System.IO.Path.Combine(dirB, "plain.bin");
                Ensure(pathA);
                IntPtr h1;
                // Read and write, so the open reaches the server and the
                // spike knows about it.
                int st = Open(pathA, FILE_READ_DATA | FILE_WRITE_DATA, 7, FILE_OPEN, false, out h1);
                if (st != 0) return "first:" + Name(st);
                string result;
                try {
                    bool ok = DeleteFileW(pathB);
                    result = "delete=" + (ok ? "OK" : ("error " + Marshal.GetLastWin32Error())) + " probe=" + Probe(pathB);
                } finally { Close(h1); }
                return result + " end=" + Probe(pathA);
            };
            string ntfs = run(ntfsDir, ntfsDir), vol = run(volDirA, volDirB);
            return new Row { Case = "plain-delete", First = "RW-/RWD", Second = "DeleteFileW", Ntfs = ntfs, Volume = vol,
                Verdict = ntfs == vol ? "match" : "deviation" };
        }
    }
}
