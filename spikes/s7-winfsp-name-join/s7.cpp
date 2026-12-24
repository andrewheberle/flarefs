/*
 * s7.cpp: spike S7 of FlareFS (#650).
 *
 * Shows that WinFsp joins a new open to an older open of the same name, and
 * that the new open's mapped view then shares the older open's data section,
 * when a file changes behind the driver. It uses WinFsp's own memfs sample
 * and nothing of FlareFS.
 *
 * It includes WinFsp's tst/memfs/memfs.cpp, whose file table is private to
 * that file, so that a "back door" can change memfs's files directly, in the
 * same process, as another machine changes the files of a network file
 * system. The back door never goes through the mount.
 *
 * For each row of the matrix it:
 *
 *   1. creates `rN` through the mount, with 5,000 bytes of 'o';
 *   2. opens it (the older open), and maps it and reads the view, unless
 *      the row is a control; and closes the handle if the row keeps only
 *      the view, or if it's the control with no older open;
 *   3. through the back door, either replaces the file (case 1: renames it
 *      to `rN.old`, and puts a new file with its own IndexNumber at `rN`) or
 *      changes its content in place (case 2), to 20,000 bytes of 'n', and
 *      calls FspFileSystemNotify as FlareFS's client does for that change;
 *   4. opens `rN` again (the new open), reads it with ReadFile, then maps
 *      it, reads the view, writes "NEW!" at its start and flushes it;
 *   5. reports what each read showed, and what `rN` and `rN.old` hold after
 *      the flush and once everything is closed.
 *
 * The same rows run on NTFS, in a temporary folder, as a control: there the
 * file is replaced with ordinary renames, and changed through another
 * handle.
 *
 * Usage: s7.exe [--expect FINDINGS.md]
 *
 * With --expect, it compares each row with the one between the
 * `<!-- s7:results -->` markers of that file, and exits with 1 if any
 * differs.
 */

#include "memfs.cpp"

#include <cctype>
#include <cstdio>
#include <cstring>
#include <fstream>
#include <string>
#include <vector>

static const DWORD OldSize = 5000, NewSize = 20000;
static const char OldByte = 'o', NewByte = 'n';
static const char Mark[] = "NEW!";
static const DWORD Settle = 250;  /* ms for the asynchronous notifications */
static const DWORD Linger = 1000; /* ms for writes after the last close */

enum Case { Replaced, InPlace };
enum Older { HandleAndView, ViewOnly, HandleOnly, NoOlderOpen };
enum Access { ReadWrite, ReadOnly };

/*
 * Content summaries, such as `NEW! + o*4996 + NUL*15000`.
 */

static std::string Summary(const std::string &Data)
{
    if (Data.empty())
        return "empty";

    std::string Out;
    size_t I = 0;
    if (0 == Data.compare(0, sizeof Mark - 1, Mark))
    {
        Out = Mark;
        I = sizeof Mark - 1;
    }
    for (int Runs = 0; Data.size() > I; Runs++)
    {
        size_t J = I;
        while (Data.size() > J && Data[J] == Data[I])
            J++;
        if (!Out.empty())
            Out += " + ";
        if (4 <= Runs)
        {
            Out += "...";
            break;
        }
        unsigned char C = (unsigned char)Data[I];
        char Buf[64];
        if (0 == C)
            snprintf(Buf, sizeof Buf, "NUL*%zu", J - I);
        else if (0x21 <= C && 0x7f > C && '|' != C && '*' != C && '+' != C)
            snprintf(Buf, sizeof Buf, "%c*%zu", C, J - I);
        else
            snprintf(Buf, sizeof Buf, "0x%02x*%zu", C, J - I);
        Out += Buf;
        I = J;
    }
    return Out;
}

static std::string Error(DWORD Code)
{
    char Buf[32];
    snprintf(Buf, sizeof Buf, "error %lu", (unsigned long)Code);
    return Buf;
}

static std::string Exception(DWORD Code)
{
    char Buf[48];
    snprintf(Buf, sizeof Buf, "exception 0x%08lx", (unsigned long)Code);
    return Buf;
}

/*
 * Copies to or from a mapped view, catching the exceptions a view raises
 * when its pages can't be read or written.
 */
static DWORD CopyGuarded(void *Dst, const void *Src, size_t Size)
{
#if defined(_MSC_VER)
    __try
    {
        memcpy(Dst, Src, Size);
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
        return GetExceptionCode();
    }
#else
    memcpy(Dst, Src, Size);
#endif
    return 0;
}

static UINT64 FileId(HANDLE Handle)
{
    BY_HANDLE_FILE_INFORMATION Info;
    if (!GetFileInformationByHandle(Handle, &Info))
        return 0;
    return ((UINT64)Info.nFileIndexHigh << 32) | Info.nFileIndexLow;
}

static HANDLE OpenShared(const std::wstring &Path, DWORD Access, DWORD Disposition)
{
    return CreateFileW(Path.c_str(), Access,
        FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE, 0,
        Disposition, FILE_ATTRIBUTE_NORMAL, 0);
}

/* Reads a file from its start with ReadFile, or says why it couldn't. */
static std::string ReadFromStart(HANDLE Handle)
{
    std::string Data(64 * 1024, '\0');
    LARGE_INTEGER Zero = { 0 };
    DWORD Read = 0;
    if (!SetFilePointerEx(Handle, Zero, 0, FILE_BEGIN) ||
        !ReadFile(Handle, &Data[0], (DWORD)Data.size(), &Read, 0))
        return Error(GetLastError());
    Data.resize(Read);
    return Summary(Data);
}

static bool WriteAll(HANDLE Handle, const std::string &Data)
{
    DWORD Written = 0;
    return WriteFile(Handle, Data.data(), (DWORD)Data.size(), &Written, 0) &&
        Data.size() == Written;
}

/* Creates a file with its content through a file system's own API. */
static bool CreateWith(const std::wstring &Path, const std::string &Data, UINT64 *PId)
{
    HANDLE Handle = OpenShared(Path, GENERIC_READ | GENERIC_WRITE, CREATE_NEW);
    if (INVALID_HANDLE_VALUE == Handle)
        return false;
    bool Ok = WriteAll(Handle, Data);
    if (0 != PId)
        *PId = FileId(Handle);
    CloseHandle(Handle);
    return Ok;
}

/*
 * The file systems a row runs on.
 */

struct FileSystem
{
    virtual ~FileSystem() {}
    virtual std::string Name() = 0;
    virtual std::string Timeout() = 0;
    virtual std::wstring Path(const std::wstring &Name) = 0;
    /* Replaces Name with a new file, keeping the old one as OldName, and
     * returns the new file's ID, or 0 if it couldn't. */
    virtual UINT64 Replace(const std::wstring &Name, const std::wstring &OldName,
        const std::string &Data) = 0;
    /* Changes the content of Name in place. */
    virtual bool ChangeInPlace(const std::wstring &Name, const std::string &Data) = 0;
    /* What a file holds now, as the file system has it. */
    virtual std::string Content(const std::wstring &Name) = 0;
};

/* NTFS, in a folder of its own, changed through its own API. */
struct Ntfs : FileSystem
{
    std::wstring Dir;

    std::string Name() { return "NTFS"; }
    std::string Timeout() { return "-"; }
    std::wstring Path(const std::wstring &Name) { return Dir + Name; }

    UINT64 Replace(const std::wstring &Name, const std::wstring &OldName, const std::string &Data)
    {
        UINT64 Id = 0;
        if (!MoveFileExW(Path(Name).c_str(), Path(OldName).c_str(), 0))
            return 0;
        if (!CreateWith(Path(Name), Data, &Id))
            return 0;
        return Id;
    }

    bool ChangeInPlace(const std::wstring &Name, const std::string &Data)
    {
        HANDLE Handle = OpenShared(Path(Name), GENERIC_WRITE, OPEN_EXISTING);
        if (INVALID_HANDLE_VALUE == Handle)
            return false;
        bool Ok = WriteAll(Handle, Data);
        CloseHandle(Handle);
        return Ok;
    }

    std::string Content(const std::wstring &Name)
    {
        HANDLE Handle = OpenShared(Path(Name), GENERIC_READ, OPEN_EXISTING);
        if (INVALID_HANDLE_VALUE == Handle)
            return Error(GetLastError());
        std::string Result = ReadFromStart(Handle);
        CloseHandle(Handle);
        return Result;
    }
};

/*
 * memfs, mounted on a drive letter, as a disk or a network file system.
 *
 * It is created case-insensitive and with FlushAndPurgeOnCleanup, as
 * FlareFS's client mounts. Its file context is set to UserContext2, one
 * for each open, as go-winfsp sets it for FlareFS, unless Stock is set.
 * memfs as shipped keeps one for each of the driver's FileNodes, so a
 * joined open is also handed the older file's context.
 */
struct Memfs : FileSystem
{
    bool Net;
    ULONG InfoTimeout;
    bool Stock;
    MEMFS *M = 0;
    FSP_FILE_SYSTEM *Fs = 0;
    std::wstring Root;

    Memfs(bool Net, ULONG InfoTimeout, bool Stock = false) :
        Net(Net), InfoTimeout(InfoTimeout), Stock(Stock) {}

    std::string Name()
    {
        return std::string(Net ? "memfs network" : "memfs disk") + (Stock ? ", as shipped" : "");
    }
    std::string Timeout()
    {
        char Buf[32];
        snprintf(Buf, sizeof Buf, "%lu ms", (unsigned long)InfoTimeout);
        return Buf;
    }
    std::wstring Path(const std::wstring &Name) { return Root + Name; }

    NTSTATUS Mount()
    {
        WCHAR Prefix[64];
        swprintf_s(Prefix, 64, L"\\s7\\net%lu", (unsigned long)InfoTimeout);
        NTSTATUS Result = MemfsCreate(
            (Net ? MemfsNet : MemfsDisk) | MemfsCaseInsensitive | MemfsFlushAndPurgeOnCleanup,
            InfoTimeout, 1024, 64 * 1024 * 1024, Net ? Prefix : 0, 0, &M);
        if (!NT_SUCCESS(Result))
            return Result;
        Fs = MemfsFileSystem(M);
        Fs->UmFileContextIsUserContext2 = !Stock;
        Result = FspFileSystemSetMountPoint(Fs, 0);
        if (!NT_SUCCESS(Result))
            return Result;
        Result = MemfsStart(M);
        if (!NT_SUCCESS(Result))
            return Result;
        Root = std::wstring(FspFileSystemMountPoint(Fs)) + L"\\";
        return STATUS_SUCCESS;
    }

    void Unmount()
    {
        if (0 == M)
            return;
        FspFileSystemRemoveMountPoint(Fs);
        MemfsStop(M);
        MemfsDelete(M);
        M = 0;
        Fs = 0;
    }

    /* Holds memfs's operation guard exclusively, so that no operation
     * that takes it, such as an open or a rename, runs while the back door
     * changes the file table. Reads and writes don't take it, but nothing
     * reads or writes then: the program is between calls, and no view has
     * been written. */
    struct Guard
    {
        SRWLOCK *Lock;
        Guard(FSP_FILE_SYSTEM *Fs) : Lock(&Fs->OpGuardLock) { AcquireSRWLockExclusive(Lock); }
        ~Guard() { ReleaseSRWLockExclusive(Lock); }
    };

    MEMFS_FILE_NODE *Node(const std::wstring &Name)
    {
        WCHAR Key[MEMFS_MAX_PATH];
        swprintf_s(Key, MEMFS_MAX_PATH, L"\\%s", Name.c_str());
        return MemfsFileNodeMapGet(M->FileNodeMap, Key);
    }

    static void SetData(MEMFS_FILE_NODE *Node, const std::string &Data)
    {
        UINT64 AllocationUnit = MEMFS_SECTOR_SIZE * MEMFS_SECTORS_PER_ALLOCATION_UNIT;
        UINT64 AllocationSize = (Data.size() + AllocationUnit - 1) / AllocationUnit * AllocationUnit;
        PVOID FileData = LargeHeapRealloc(Node->FileData, (SIZE_T)AllocationSize);
        memset(FileData, 0, (size_t)AllocationSize);
        memcpy(FileData, Data.data(), Data.size());
        Node->FileData = FileData;
        Node->FileInfo.AllocationSize = AllocationSize;
        Node->FileInfo.FileSize = Data.size();
        Node->FileInfo.LastAccessTime =
        Node->FileInfo.LastWriteTime =
        Node->FileInfo.ChangeTime = MemfsGetSystemTime();
    }

    /* Sends notifications as FlareFS's client does (its WinFsp Notifier):
     * all in one FspFileSystemNotify call, between NotifyBegin and End. */
    NTSTATUS Notify(const std::vector<std::pair<std::wstring, std::pair<UINT32, UINT32>>> &Changes)
    {
        UINT8 Buffer[4096];
        ULONG Bytes = 0;
        for (const auto &C : Changes)
        {
            union
            {
                FSP_FSCTL_NOTIFY_INFO V;
                UINT8 B[sizeof(FSP_FSCTL_NOTIFY_INFO) + MEMFS_MAX_PATH * sizeof(WCHAR)];
            } Info;
            std::wstring Name = L"\\" + C.first;
            Info.V.Size = (UINT16)(sizeof(FSP_FSCTL_NOTIFY_INFO) + Name.size() * sizeof(WCHAR));
            Info.V.Filter = C.second.first;
            Info.V.Action = C.second.second;
            memcpy(Info.V.FileNameBuf, Name.data(), Name.size() * sizeof(WCHAR));
            FspFileSystemAddNotifyInfo(&Info.V, Buffer, sizeof Buffer, &Bytes);
        }
        NTSTATUS Result = FspFileSystemNotifyBegin(Fs, 5000);
        if (!NT_SUCCESS(Result))
            return Result;
        Result = FspFileSystemNotify(Fs, (FSP_FSCTL_NOTIFY_INFO *)Buffer, Bytes);
        NTSTATUS EndResult = FspFileSystemNotifyEnd(Fs);
        return NT_SUCCESS(Result) ? EndResult : Result;
    }

    UINT64 Replace(const std::wstring &Name, const std::wstring &OldName, const std::string &Data)
    {
        UINT64 Id;
        {
            Guard G(Fs);
            MEMFS_FILE_NODE *Old = Node(Name);
            if (0 == Old || 0 != Node(OldName))
                return 0;

            /* rename Name to OldName */
            BOOLEAN Inserted;
            MemfsFileNodeReference(Old);
            MemfsFileNodeMapRemove(M->FileNodeMap, Old);
            swprintf_s(Old->FileName, MEMFS_MAX_PATH, L"\\%s", OldName.c_str());
            NTSTATUS Result = MemfsFileNodeMapInsert(M->FileNodeMap, Old, &Inserted);
            /* The reference taken above is kept. With memfs's own file
             * context, the joined open's Close releases the old file
             * rather than the new one, which would free it too soon. */
            if (!NT_SUCCESS(Result) || !Inserted)
                return 0;

            /* a new file at Name, with its own IndexNumber */
            WCHAR NewName[MEMFS_MAX_PATH];
            swprintf_s(NewName, MEMFS_MAX_PATH, L"\\%s", Name.c_str());
            MEMFS_FILE_NODE *New;
            if (!NT_SUCCESS(MemfsFileNodeCreate(NewName, &New)))
                return 0;
            New->FileInfo.FileAttributes = FILE_ATTRIBUTE_ARCHIVE;
            if (0 != Old->FileSecuritySize)
            {
                New->FileSecurity = malloc(Old->FileSecuritySize);
                memcpy(New->FileSecurity, Old->FileSecurity, Old->FileSecuritySize);
                New->FileSecuritySize = Old->FileSecuritySize;
            }
            SetData(New, Data);
            Result = MemfsFileNodeMapInsert(M->FileNodeMap, New, &Inserted);
            if (!NT_SUCCESS(Result) || !Inserted)
            {
                MemfsFileNodeDelete(New);
                return 0;
            }
            Id = New->FileInfo.IndexNumber;
        }

        /* FlareFS's client, for a rename away and a new name: the old
         * name removed, and both new names added. */
        NTSTATUS Result = Notify({
            { Name, { FILE_NOTIFY_CHANGE_FILE_NAME | FILE_NOTIFY_CHANGE_DIR_NAME, FILE_ACTION_REMOVED } },
            { OldName, { FILE_NOTIFY_CHANGE_FILE_NAME, FILE_ACTION_ADDED } },
            { Name, { FILE_NOTIFY_CHANGE_FILE_NAME, FILE_ACTION_ADDED } },
        });
        if (!NT_SUCCESS(Result))
            return 0;
        return Id;
    }

    bool ChangeInPlace(const std::wstring &Name, const std::string &Data)
    {
        {
            Guard G(Fs);
            MEMFS_FILE_NODE *File = Node(Name);
            if (0 == File)
                return false;
            SetData(File, Data);
        }

        /* FlareFS's client, for new content: the file modified. */
        return NT_SUCCESS(Notify({
            { Name, { FILE_NOTIFY_CHANGE_ATTRIBUTES | FILE_NOTIFY_CHANGE_SIZE |
                FILE_NOTIFY_CHANGE_LAST_WRITE, FILE_ACTION_MODIFIED } },
        }));
    }

    std::string Content(const std::wstring &Name)
    {
        Guard G(Fs);
        MEMFS_FILE_NODE *File = Node(Name);
        if (0 == File)
            return "missing";
        return Summary(std::string((const char *)File->FileData, (size_t)File->FileInfo.FileSize));
    }
};

/*
 * Rows.
 */

struct Row
{
    int N;
    Case C;
    Older O;
    Access A;
    std::string Fs, Timeout;
    std::string Id, Read, View, Flush, Doc, Old;
};

static const char *CaseName(Case C) { return Replaced == C ? "1 replaced" : "2 in place"; }
static const char *OlderName(Older O)
{
    switch (O)
    {
    case HandleAndView: return "handle and view";
    case ViewOnly: return "view only";
    case HandleOnly: return "handle only (control)";
    default: return "none (control)";
    }
}
static const char *AccessName(Access A) { return ReadWrite == A ? "read-write" : "read"; }

/* What NTFS does, and what every row should show. */
static Row Expected(Case C)
{
    Row R = {};
    std::string NewData = Summary(std::string(NewSize, NewByte));
    std::string Written = Mark + std::string(NewSize - (sizeof Mark - 1), NewByte);
    R.Id = Replaced == C ? "new" : "same";
    R.Read = NewData;
    R.View = NewData;
    R.Flush = "ok";
    R.Doc = Summary(Written);
    R.Old = Replaced == C ? Summary(std::string(OldSize, OldByte)) : "-";
    return R;
}

static bool AsExpected(const Row &R)
{
    Row E = Expected(R.C);
    return R.Id == E.Id && R.Read == E.Read && R.View == E.View && R.Flush == E.Flush &&
        R.Doc == E.Doc && R.Old == E.Old;
}

static std::string Line(const Row &R)
{
    char Num[16];
    snprintf(Num, sizeof Num, "%d", R.N);
    return std::string("| ") + Num + " | " + CaseName(R.C) + " | " + R.Fs + " | " + R.Timeout +
        " | " + OlderName(R.O) + " | " + (NoOlderOpen == R.O ? "-" : AccessName(R.A)) + " | " + R.Id + " | " + R.Read +
        " | " + R.View + " | " + R.Flush + " | " + R.Doc + " | " + R.Old + " | " +
        (AsExpected(R) ? "yes" : "**no**") + " |";
}

/* "X", or "X, then Y" if it changed after the last close. */
static std::string Then(const std::string &AfterFlush, const std::string &AtEnd)
{
    return AfterFlush == AtEnd ? AfterFlush : AfterFlush + ", then " + AtEnd;
}

static Row Run(FileSystem &Fs, int N, Case C, Older O, Access A)
{
    Row R = {};
    R.N = N;
    R.C = C;
    R.O = O;
    R.A = A;
    R.Fs = Fs.Name();
    R.Timeout = Fs.Timeout();
    R.Id = R.Read = R.View = R.Flush = R.Doc = R.Old = "-";

    WCHAR Buf[32];
    swprintf_s(Buf, 32, L"r%d", N);
    std::wstring Name = Buf, OldName = Name + L".old";

    /* 1. the file, as it was */
    if (!CreateWith(Fs.Path(Name), std::string(OldSize, OldByte), 0))
    {
        R.Id = "create: " + Error(GetLastError());
        return R;
    }

    /* 2. the older open, and its view */
    HANDLE Older = OpenShared(Fs.Path(Name),
        ReadWrite == A ? GENERIC_READ | GENERIC_WRITE : GENERIC_READ, OPEN_EXISTING);
    if (INVALID_HANDLE_VALUE == Older)
    {
        R.Id = "older open: " + Error(GetLastError());
        return R;
    }
    UINT64 OlderId = FileId(Older);
    PVOID OlderView = 0;
    if (HandleAndView == O || ViewOnly == O)
    {
        HANDLE Mapping = CreateFileMappingW(Older, 0,
            ReadWrite == A ? PAGE_READWRITE : PAGE_READONLY, 0, 0, 0);
        if (0 != Mapping)
        {
            OlderView = MapViewOfFile(Mapping, ReadWrite == A ? FILE_MAP_WRITE : FILE_MAP_READ, 0, 0, 0);
            CloseHandle(Mapping);
        }
        if (0 == OlderView)
        {
            R.Id = "older view: " + Error(GetLastError());
            CloseHandle(Older);
            return R;
        }
        /* bring its pages in */
        std::string Seen(OldSize, '\0');
        CopyGuarded(&Seen[0], OlderView, OldSize);
    }
    if (ViewOnly == O || NoOlderOpen == O)
    {
        CloseHandle(Older);
        Older = INVALID_HANDLE_VALUE;
    }

    /* 3. the change behind the driver */
    UINT64 NewId = OlderId;
    std::string NewData(NewSize, NewByte);
    if (Replaced == C)
        NewId = Fs.Replace(Name, OldName, NewData);
    if (Replaced == C ? 0 == NewId : !Fs.ChangeInPlace(Name, NewData))
        R.Id = "change failed";
    else
    {
        Sleep(Settle);

        /* 4. the new open: ReadFile, then a view */
        HANDLE New = OpenShared(Fs.Path(Name), GENERIC_READ | GENERIC_WRITE, OPEN_EXISTING);
        if (INVALID_HANDLE_VALUE == New)
            R.Id = "new open: " + Error(GetLastError());
        else
        {
            UINT64 Id = FileId(New);
            if (Replaced == C)
                R.Id = Id == NewId ? "new" : Id == OlderId ? "old" : "other";
            else
                R.Id = Id == OlderId ? "same" : "other";

            R.Read = ReadFromStart(New);

            LARGE_INTEGER Size = { 0 };
            GetFileSizeEx(New, &Size);
            HANDLE Mapping = CreateFileMappingW(New, 0, PAGE_READWRITE, 0, 0, 0);
            PVOID View = 0;
            if (0 == Mapping)
                R.View = "mapping: " + Error(GetLastError());
            else
            {
                View = MapViewOfFile(Mapping, FILE_MAP_WRITE, 0, 0, 0);
                if (0 == View)
                    R.View = "view: " + Error(GetLastError());
                CloseHandle(Mapping);
            }
            if (0 != View)
            {
                std::string Seen((size_t)Size.QuadPart, '\0');
                DWORD Code = CopyGuarded(&Seen[0], View, Seen.size());
                R.View = 0 == Code ? Summary(Seen) : Exception(Code);

                Code = CopyGuarded(View, Mark, sizeof Mark - 1);
                if (0 != Code)
                    R.Flush = "write: " + Exception(Code);
                else
                    R.Flush = FlushViewOfFile(View, 0) ? "ok" : Error(GetLastError());

                R.Doc = Fs.Content(Name);
                if (Replaced == C)
                    R.Old = Fs.Content(OldName);

                UnmapViewOfFile(View);
            }
            CloseHandle(New);
        }
    }

    /* 5. close everything, and look again */
    if (0 != OlderView)
        UnmapViewOfFile(OlderView);
    if (INVALID_HANDLE_VALUE != Older)
        CloseHandle(Older);
    if ("-" != R.Doc)
    {
        Sleep(Linger);
        R.Doc = Then(R.Doc, Fs.Content(Name));
        if (Replaced == C)
            R.Old = Then(R.Old, Fs.Content(OldName));
    }
    return R;
}

static void RunAll(FileSystem &Fs, int &N, std::vector<Row> &Rows)
{
    for (Case C : { Replaced, InPlace })
        for (Older O : { HandleAndView, ViewOnly, HandleOnly, NoOlderOpen })
            for (Access A : { ReadWrite, ReadOnly })
            {
                if (NoOlderOpen == O && ReadOnly == A)
                    continue;
                Row R = Run(Fs, ++N, C, O, A);
                printf("%s\n", Line(R).c_str());
                fflush(stdout);
                Rows.push_back(R);
            }
}

/*
 * Versions.
 */

static std::string FileVersion(HMODULE Module)
{
    WCHAR Path[MAX_PATH];
    if (0 == GetModuleFileNameW(Module, Path, MAX_PATH))
        return "unknown";
    DWORD Ignored;
    DWORD Size = GetFileVersionInfoSizeW(Path, &Ignored);
    std::vector<BYTE> Info(Size);
    VS_FIXEDFILEINFO *Fixed;
    UINT Length;
    if (0 == Size || !GetFileVersionInfoW(Path, 0, Size, Info.data()) ||
        !VerQueryValueW(Info.data(), L"\\", (LPVOID *)&Fixed, &Length))
        return "unknown";
    char Buf[64];
    snprintf(Buf, sizeof Buf, "%u.%u.%u", HIWORD(Fixed->dwFileVersionMS),
        LOWORD(Fixed->dwFileVersionMS), HIWORD(Fixed->dwFileVersionLS));
    return Buf;
}

static std::string WindowsVersion()
{
    const char *Key = "SOFTWARE\\Microsoft\\Windows NT\\CurrentVersion";
    char Product[128] = "Windows", Display[64] = "", Build[32] = "?";
    DWORD Ubr = 0, Size;
    Size = sizeof Product;
    RegGetValueA(HKEY_LOCAL_MACHINE, Key, "ProductName", RRF_RT_REG_SZ, 0, Product, &Size);
    Size = sizeof Display;
    RegGetValueA(HKEY_LOCAL_MACHINE, Key, "DisplayVersion", RRF_RT_REG_SZ, 0, Display, &Size);
    Size = sizeof Build;
    RegGetValueA(HKEY_LOCAL_MACHINE, Key, "CurrentBuildNumber", RRF_RT_REG_SZ, 0, Build, &Size);
    Size = sizeof Ubr;
    RegGetValueA(HKEY_LOCAL_MACHINE, Key, "UBR", RRF_RT_REG_DWORD, 0, &Ubr, &Size);
    char Buf[256];
    snprintf(Buf, sizeof Buf, "%s %s, build %s.%lu", Product, Display, Build, (unsigned long)Ubr);
    return Buf;
}

/*
 * Expectations from FINDINGS.md.
 */

static std::vector<std::string> RecordedRows(const wchar_t *Path)
{
    std::vector<std::string> Rows;
#if defined(_MSC_VER)
    std::ifstream In(Path);
#else
    char Narrow[MAX_PATH];
    WideCharToMultiByte(CP_UTF8, 0, Path, -1, Narrow, MAX_PATH, 0, 0);
    std::ifstream In(Narrow);
#endif
    std::string L;
    bool Inside = false;
    while (std::getline(In, L))
    {
        if (!L.empty() && '\r' == L.back())
            L.pop_back();
        if (L == "<!-- s7:results -->")
            Inside = true;
        else if (L == "<!-- /s7:results -->")
            Inside = false;
        else if (Inside && 2 < L.size() && 0 == L.compare(0, 2, "| ") && isdigit((unsigned char)L[2]))
            Rows.push_back(L);
    }
    return Rows;
}

int wmain(int argc, wchar_t **argv)
{
    const wchar_t *ExpectW = 0;
    for (int I = 1; argc > I; I++)
        if (0 == wcscmp(argv[I], L"--expect") && argc > I + 1)
            ExpectW = argv[++I];
        else
        {
            fwprintf(stderr, L"usage: s7 [--expect FINDINGS.md]\n");
            return 2;
        }

    PVOID Module;
    if (!NT_SUCCESS(FspLoad(&Module)))
    {
        fprintf(stderr, "s7: WinFsp is not installed\n");
        return 2;
    }

    printf("WinFsp: %s (winfsp-x64.dll)\n", FileVersion((HMODULE)Module).c_str());
    printf("Windows: %s\n\n", WindowsVersion().c_str());

    Row E1 = Expected(Replaced), E2 = Expected(InPlace);
    printf("Expected, as on NTFS:\n\n");
    printf("| Case | New open's ID | ReadFile shows | New view shows | FlushViewOfFile | `rN` after | `rN.old` after |\n");
    printf("|---|---|---|---|---|---|---|\n");
    for (const Row *E : { &E1, &E2 })
        printf("| %s | %s | %s | %s | %s | %s | %s |\n", CaseName(E == &E1 ? Replaced : InPlace),
            E->Id.c_str(), E->Read.c_str(), E->View.c_str(), E->Flush.c_str(), E->Doc.c_str(), E->Old.c_str());
    printf("\nWhat happened:\n\n");
    printf("| # | Case | File system | File info timeout | Older open | Its access | New open's ID | "
        "ReadFile shows | New view shows | FlushViewOfFile | `rN` after | `rN.old` after | As expected |\n");
    printf("|---|---|---|---|---|---|---|---|---|---|---|---|---|\n");
    fflush(stdout);

    std::vector<Row> Rows;
    int N = 0;

    {
        WCHAR Temp[MAX_PATH];
        GetTempPathW(MAX_PATH, Temp);
        Ntfs Fs;
        Fs.Dir = std::wstring(Temp) + L"s7-ntfs-" + std::to_wstring(GetCurrentProcessId()) + L"\\";
        if (!CreateDirectoryW(Fs.Dir.c_str(), 0))
        {
            fprintf(stderr, "s7: cannot create the NTFS folder: %lu\n", GetLastError());
            return 2;
        }
        RunAll(Fs, N, Rows);
    }

    /* memfs with a context for each open, as a disk and a network file
     * system, at both timeouts; then memfs as shipped. */
    struct Config { bool Net; ULONG Timeout; bool Stock; };
    for (const Config &Cf : std::vector<Config>{
        { false, 0, false }, { false, 1000, false }, { true, 0, false }, { true, 1000, false },
        { false, 1000, true } })
    {
        Memfs Fs(Cf.Net, Cf.Timeout, Cf.Stock);
        NTSTATUS Result = Fs.Mount();
        if (!NT_SUCCESS(Result))
        {
            fprintf(stderr, "s7: cannot mount %s: 0x%08lx\n", Fs.Name().c_str(), (unsigned long)Result);
            return 2;
        }
        RunAll(Fs, N, Rows);
        Fs.Unmount();
    }

    if (0 == ExpectW)
        return 0;

    char Expect[MAX_PATH];
    WideCharToMultiByte(CP_UTF8, 0, ExpectW, -1, Expect, MAX_PATH, 0, 0);
    std::vector<std::string> Recorded = RecordedRows(ExpectW);
    int Differ = 0;
    for (size_t I = 0; Rows.size() > I; I++)
    {
        std::string Got = Line(Rows[I]);
        if (Recorded.size() <= I || Recorded[I] != Got)
        {
            if (0 == Differ++)
                printf("\nRows that differ from %s:\n\n", Expect);
            printf("recorded: %s\nnow:      %s\n", Recorded.size() > I ? Recorded[I].c_str() : "(none)", Got.c_str());
        }
    }
    if (Recorded.size() != Rows.size())
    {
        printf("\n%s records %zu rows, and %zu ran.\n", Expect, Recorded.size(), Rows.size());
        Differ++;
    }
    if (0 != Differ)
        return 1;
    printf("\nEvery row is as %s records.\n", Expect);
    return 0;
}
